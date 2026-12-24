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
)

// UnaryServerInterceptor returns a gRPC unary interceptor that logs access events.
// A panicking handler is logged with status 500 and the panic is re-raised.
func (c *Client) UnaryServerInterceptor(module string) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		if c.shouldSkipGRPC(ctx, info.FullMethod) {
			return handler(ctx, req)
		}

		start := time.Now()
		ctx = activityctx.WithErrorBag(ctx)
		ctx = attachTraceContext(ctx, incomingTraceparentFromGRPC(ctx))
		defer activityctx.Enter(ctx)()

		if c.disabled {
			return handler(ctx, req)
		}
		c.captureLines(ctx)

		record := func(resp interface{}, err error, stack []byte) {
			requestCode := ""
			if c.requestCodeField {
				requestCode = extractRequestCode(req)
			}

			statusCode := grpcStatusCode(err)
			var responseBody interface{}
			if !c.capture.DisableResponseBody {
				responseBody = capturedMessage(resp, c.capture.MaxCaptureBytes)
			}

			event := AccessLogEvent{
				Service:       c.serviceName,
				Module:        module,
				Handler:       buildHandlerName(info.FullMethod, requestCode),
				Method:        "gRPC",
				Path:          info.FullMethod,
				Route:         info.FullMethod,
				Transport:     TransportGRPC,
				RequestCode:   requestCode,
				StatusCode:    statusCode,
				RequestParams: buildGRPCRequestParams(ctx, req, c.capture.MaxCaptureBytes),
				ResponseBody:  responseBodyIfSuccess(err, statusCode, responseBody),
				Error:         buildErrorFromGRPCContext(ctx, err, responseBody, statusCode),
				Timestamp:     eventTimestamp(),
				GRPCCode:      status.Code(err).String(),
			}
			setDurationFromStart(&event, start)
			event.RequestBytes = int64(protoSize(req))
			event.ResponseBytes = int64(protoSize(resp))
			c.describeGRPC(ctx, &event)
			describeError(event.Error, err, stack)
			c.addLines(&event, ctx)

			event.Actor = captureActorFromGRPCContext(ctx, c)
			applyTraceFields(&event, traceFieldsFromContext(ctx))

			c.publish(event, func() RequestInfo { return grpcRequestInfo(ctx, info.FullMethod, req) })
		}

		completed := false
		defer func() {
			if completed {
				return
			}
			if r := recover(); r != nil {
				record(nil, status.Error(codes.Internal, fmt.Sprintf("panic: %v", r)), debug.Stack())
				panic(r)
			}
		}()

		resp, err := handler(ctx, req)
		completed = true

		record(resp, err, nil)
		return resp, err
	}
}
