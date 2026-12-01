package accesslog

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

const (
	// timestampLayout is RFC 3339 with milliseconds, so events sort correctly.
	timestampLayout = "2006-01-02T15:04:05.000Z07:00"
	maxStackBytes   = 8 << 10
)

func eventTimestamp() string {
	return time.Now().UTC().Format(timestampLayout)
}

// describeError adds the root cause type, or the stack of a panic.
func describeError(failure *AccessLogError, err error, stack []byte) {
	if failure == nil {
		return
	}
	if stack != nil {
		failure.Type = "panic"
		failure.Stack = string(stack[:min(len(stack), maxStackBytes)])
		return
	}
	if err == nil {
		return
	}
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	failure.Type = fmt.Sprintf("%T", err)
}

// httpRequestID prefers the caller's ID, then one set by middleware.
func (c *Client) httpRequestID(ctx echo.Context) string {
	for _, name := range c.requestIDHeaders {
		if id := ctx.Request().Header.Get(name); id != "" {
			return id
		}
		if id := ctx.Response().Header().Get(name); id != "" {
			return id
		}
	}
	return ""
}

func httpRequestBytes(ctx echo.Context) int64 {
	if length := ctx.Request().ContentLength; length > 0 {
		return length
	}
	body, _ := ctx.Get(cachedBodyKey).([]byte)
	return int64(len(body))
}

// describeGRPC adds the request ID and, when enabled, the caller.
func (c *Client) describeGRPC(ctx context.Context, event *AccessLogEvent) {
	md, _ := metadata.FromIncomingContext(ctx)
	for _, name := range c.requestIDHeaders {
		if id := firstMetadata(md, name); id != "" {
			event.RequestID = id
			break
		}
	}
	if !c.capture.ClientInfo {
		return
	}
	info := &ClientInfo{UserAgent: firstMetadata(md, "user-agent")}
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		info.IP = p.Addr.String()
		if host, _, err := net.SplitHostPort(info.IP); err == nil {
			info.IP = host
		}
	}
	event.Client = info
}
