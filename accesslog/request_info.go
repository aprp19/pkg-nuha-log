package accesslog

import (
	"context"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
)

// RequestInfo describes a request to the Skip and TenantResolver hooks.
type RequestInfo struct {
	Transport string
	// Method is the HTTP method, or "gRPC".
	Method string
	// Path is the URL path, or the full gRPC method name.
	Path string
	// Route is the Echo route pattern, or the full gRPC method name.
	Route   string
	Context context.Context
	// Request is the unary gRPC request message, so a resolver can read fields
	// such as a tenant ID that travel in the message. Nil on HTTP and streams.
	Request any

	header func(name string) string
}

// Header returns an HTTP header or the first gRPC metadata value.
func (r RequestInfo) Header(name string) string {
	if r.header == nil {
		return ""
	}
	return r.header(name)
}

func echoRequestInfo(c echo.Context) RequestInfo {
	req := c.Request()
	return RequestInfo{
		Transport: TransportHTTP,
		Method:    req.Method,
		Path:      req.URL.Path,
		Route:     c.Path(),
		Context:   req.Context(),
		header:    req.Header.Get,
	}
}

func grpcRequestInfo(ctx context.Context, fullMethod string, req any) RequestInfo {
	return RequestInfo{
		Request:   req,
		Transport: TransportGRPC,
		Method:    "gRPC",
		Path:      fullMethod,
		Route:     fullMethod,
		Context:   ctx,
		header: func(name string) string {
			if md, ok := metadata.FromIncomingContext(ctx); ok {
				return firstMetadata(md, name)
			}
			return ""
		},
	}
}
