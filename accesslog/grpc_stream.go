package accesslog

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/aprp19/pkg-nuha-log/internal/activityctx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// streamCapture keeps the first message in each direction and counts the rest,
// so a long stream costs little more than a short one.
type streamCapture struct {
	firstRequest  interface{}
	response      interface{}
	chunkCount    int
	totalBytes    int64
	received      int
	sent          int
	requestBytes  int64
	responseBytes int64
}

type wrappedServerStream struct {
	grpc.ServerStream
	ctx     context.Context
	capture *streamCapture
}

// Context exposes the trace and error-capture context to the handler.
func (w *wrappedServerStream) Context() context.Context {
	return w.ctx
}

func (w *wrappedServerStream) RecvMsg(m interface{}) error {
	err := w.ServerStream.RecvMsg(m)
	if err != nil {
		return err
	}

	if w.capture == nil {
		return nil
	}

	w.capture.received++
	w.capture.requestBytes += int64(protoSize(m))

	if w.capture.firstRequest == nil {
		w.capture.firstRequest = cloneProtoMessage(m)
	}

	if chunk, ok := extractByteChunk(m); ok {
		w.capture.chunkCount++
		w.capture.totalBytes += int64(len(chunk))
	}

	return nil
}

func (w *wrappedServerStream) SendMsg(m interface{}) error {
	if w.capture != nil {
		w.capture.sent++
		w.capture.responseBytes += int64(protoSize(m))
		if w.capture.response == nil {
			w.capture.response = cloneProtoMessage(m)
		}
	}
	return w.ServerStream.SendMsg(m)
}

func cloneProtoMessage(m interface{}) interface{} {
	if pm, ok := m.(proto.Message); ok {
		return proto.Clone(pm)
	}
	return m
}

func extractByteChunk(m interface{}) ([]byte, bool) {
	type chunkGetter interface {
		GetChunk() []byte
	}
	if cg, ok := m.(chunkGetter); ok {
		chunk := cg.GetChunk()
		if len(chunk) > 0 {
			return chunk, true
		}
	}

	type fileContentGetter interface {
		GetFileContent() []byte
	}
	if fg, ok := m.(fileContentGetter); ok {
		content := fg.GetFileContent()
		if len(content) > 0 {
			return content, true
		}
	}

	return nil, false
}

func buildStreamRequestParams(capture *streamCapture) map[string]interface{} {
	params := map[string]interface{}{}

	if capture.firstRequest != nil {
		params["body"] = protoToSanitizedValue(capture.firstRequest)
	}

	if capture.received > 0 || capture.sent > 0 {
		stream := map[string]interface{}{
			"messages_received": capture.received,
			"messages_sent":     capture.sent,
		}
		if capture.chunkCount > 0 {
			stream["chunk_count"] = capture.chunkCount
			stream["total_bytes"] = capture.totalBytes
		}
		params["stream"] = stream
	}

	return params
}

// StreamServerInterceptor returns a gRPC stream interceptor that logs access events.
// A panicking handler is logged with status 500 and the panic is re-raised.
func (c *Client) StreamServerInterceptor(module string) grpc.StreamServerInterceptor {
	return func(
		srv interface{},
		ss grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		if c.shouldSkipGRPC(ss.Context(), info.FullMethod) {
			return handler(srv, ss)
		}

		start := time.Now()
		streamCtx := activityctx.WithErrorBag(ss.Context())
		streamCtx = attachTraceContext(streamCtx, incomingTraceparentFromGRPC(streamCtx))
		defer activityctx.Enter(streamCtx)()

		wrapped := &wrappedServerStream{ServerStream: ss, ctx: streamCtx}
		if c.disabled {
			return handler(srv, wrapped)
		}

		c.captureLines(streamCtx)
		capture := &streamCapture{}
		wrapped.capture = capture

		record := func(err error, stack []byte) {
			statusCode := grpcStatusCode(err)
			var responseBody interface{}
			if !c.capture.DisableResponseBody {
				responseBody = capturedMessage(capture.response, c.capture.MaxCaptureBytes)
			}

			event := AccessLogEvent{
				Service:       c.serviceName,
				Module:        module,
				Handler:       shortMethodName(info.FullMethod),
				Method:        "gRPC",
				Path:          info.FullMethod,
				Route:         info.FullMethod,
				Transport:     TransportGRPC,
				StatusCode:    statusCode,
				RequestParams: buildStreamRequestParams(capture),
				ResponseBody:  responseBodyIfSuccess(err, statusCode, responseBody),
				Error:         buildErrorFromGRPCContext(streamCtx, err, responseBody, statusCode),
				Timestamp:     eventTimestamp(),
				GRPCCode:      status.Code(err).String(),
			}
			setDurationFromStart(&event, start)
			event.RequestBytes = capture.requestBytes
			event.ResponseBytes = capture.responseBytes
			c.describeGRPC(streamCtx, &event)
			describeError(event.Error, err, stack)
			c.addLines(&event, streamCtx)

			event.Actor = captureActorFromGRPCContext(streamCtx, c)
			applyTraceFields(&event, traceFieldsFromContext(streamCtx))

			c.publish(event, func() RequestInfo { return grpcRequestInfo(streamCtx, info.FullMethod, nil) })
		}

		completed := false
		defer func() {
			if completed {
				return
			}
			if r := recover(); r != nil {
				record(status.Error(codes.Internal, fmt.Sprintf("panic: %v", r)), debug.Stack())
				panic(r)
			}
		}()

		err := handler(srv, wrapped)
		completed = true

		record(err, nil)
		return err
	}
}
