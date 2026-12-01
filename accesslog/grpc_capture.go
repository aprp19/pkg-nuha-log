package accesslog

import (
	"context"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var protoJSONMarshaler = protojson.MarshalOptions{
	UseProtoNames: true,
}

type requestCodeGetter interface {
	GetRequestCode() string
}

func extractRequestCode(req interface{}) string {
	if req == nil {
		return ""
	}
	if rc, ok := req.(requestCodeGetter); ok {
		return rc.GetRequestCode()
	}
	return ""
}

func shortMethodName(fullMethod string) string {
	if idx := strings.LastIndex(fullMethod, "/"); idx >= 0 && idx+1 < len(fullMethod) {
		return fullMethod[idx+1:]
	}
	return fullMethod
}

func buildHandlerName(fullMethod, requestCode string) string {
	method := shortMethodName(fullMethod)
	if requestCode == "" {
		return method
	}
	return method + "/" + requestCode
}

func protoToSanitizedValue(msg interface{}) interface{} {
	if msg == nil {
		return nil
	}

	if pm, ok := msg.(proto.Message); ok {
		data, err := protoJSONMarshaler.Marshal(pm)
		if err != nil {
			return map[string]interface{}{"_marshal_error": err.Error()}
		}
		return payload(summarizeBinary(data))
	}

	if b, ok := msg.([]byte); ok {
		return map[string]interface{}{
			"bytes_length": len(b),
		}
	}

	data, err := jsonMarshal(msg)
	if err != nil {
		return nil
	}
	return payload(data)
}

// capturedMessage converts a message, omitting one that is too large to be worth
// encoding.
func capturedMessage(msg interface{}, maxBytes int) interface{} {
	if protoSize(msg) > maxBytes {
		return omittedBody(reasonOverCaptureLimit)
	}
	return protoToSanitizedValue(msg)
}

// protoSize returns the encoded size of a protobuf message, or 0 otherwise.
func protoSize(msg interface{}) int {
	if pm, ok := msg.(proto.Message); ok {
		return proto.Size(pm)
	}
	return 0
}

func buildGRPCRequestParams(ctx context.Context, req interface{}, maxBytes int) map[string]interface{} {
	params := map[string]interface{}{
		"body": capturedMessage(req, maxBytes),
	}

	if md, ok := metadata.FromIncomingContext(ctx); ok && len(md) > 0 {
		meta := make(map[string]interface{}, len(md))
		for key, values := range md {
			if isTransportMetadata(key) {
				continue
			}
			if len(values) == 1 {
				meta[key] = values[0]
			} else {
				meta[key] = values
			}
		}
		if len(meta) > 0 {
			params["metadata"] = meta
		}
	}

	return params
}

// isTransportMetadata reports keys that repeat other event fields or describe
// only the connection.
func isTransportMetadata(key string) bool {
	switch key {
	case ":authority", "content-type", "te", "accept-encoding", "grpc-accept-encoding",
		"grpc-timeout", traceparentHeader:
		return true
	}
	return false
}

func captureActorFromGRPCContext(ctx context.Context, c *Client) Actor {
	if c.actorExtractor != nil {
		return c.actorExtractor(ctx)
	}
	return c.actors.fromGRPC(ctx)
}

func defaultGRPCActorExtractor(ctx context.Context) Actor {
	return defaultActors.fromGRPC(ctx)
}

func firstMetadata(md metadata.MD, key string) string {
	values := md.Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func grpcStatusCode(err error) int {
	if err == nil {
		return grpcCodeToHTTPStatus(codes.OK)
	}
	return grpcCodeToHTTPStatus(status.Code(err))
}
