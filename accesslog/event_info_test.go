package accesslog

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestHTTPEventDetails(t *testing.T) {
	c, rec := newTestClient(ClientConfig{Capture: CaptureConfig{ClientInfo: true}})
	req := post(`{"a":1}`)
	req.Header.Set("X-Request-Id", "req-1")
	req.Header.Set("User-Agent", "agent/1")
	serve(c, req, func(e echo.Context) error { return e.String(200, "hello") })

	event, _ := single(t, c, rec)
	if event.RequestID != "req-1" || event.RequestBytes != 7 || event.ResponseBytes != 5 {
		t.Fatalf("event = %+v", event)
	}
	if event.Client == nil || event.Client.UserAgent != "agent/1" || event.Client.IP == "" {
		t.Fatalf("client = %+v", event.Client)
	}
	if _, err := time.Parse(time.RFC3339, event.Timestamp); err != nil {
		t.Fatalf("timestamp %q: %v", event.Timestamp, err)
	}
}

func TestClientInfoIsOffByDefault(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	serve(c, get(), ok)
	if event, _ := single(t, c, rec); event.Client != nil {
		t.Fatalf("client = %+v", event.Client)
	}
}

func TestErrorTypeAndStack(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	serve(c, get(), func(echo.Context) error {
		return fmt.Errorf("read: %w", &fs.PathError{Op: "open", Path: "x", Err: errors.New("gone")})
	})
	if event, _ := single(t, c, rec); event.Error.Type != "*errors.errorString" || event.Error.Stack != "" {
		t.Fatalf("error = %+v", event.Error)
	}

	c, rec = newTestClient(ClientConfig{})
	serve(c, get(), func(echo.Context) error { panic("kaboom") })
	event, _ := single(t, c, rec)
	if event.Error.Type != "panic" || !strings.Contains(event.Error.Stack, "TestErrorTypeAndStack") {
		t.Fatalf("error = %+v", event.Error)
	}
}

func TestGRPCEventDetails(t *testing.T) {
	c, rec := newTestClient(ClientConfig{Capture: CaptureConfig{ClientInfo: true, MaxCaptureBytes: 200, MaxRequestBytes: 200}, MaxResponseBytes: 200})
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-request-id", "req-2"))
	ctx = peer.NewContext(ctx, &peer.Peer{Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 5}})
	message := wrapperspb.String(strings.Repeat("a", 300))
	_, _ = c.UnaryServerInterceptor("m")(ctx, message, &grpc.UnaryServerInfo{FullMethod: "/a/B"},
		func(context.Context, interface{}) (interface{}, error) {
			return nil, status.Error(codes.NotFound, "missing")
		})

	event, payload := single(t, c, rec)
	if event.GRPCCode != "NotFound" || event.RequestID != "req-2" || event.RequestBytes != 303 {
		t.Fatalf("event = %+v", event)
	}
	if event.Client == nil || event.Client.IP != "10.0.0.1" {
		t.Fatalf("client = %+v", event.Client)
	}
	if !strings.Contains(payload, reasonOverCaptureLimit) {
		t.Fatalf("oversized message must be omitted: %s", payload)
	}
}

func TestBase64Length(t *testing.T) {
	for encoded, want := range map[string]int{"": 0, "YQ==": 1, "YWI=": 2, "YWJj": 3} {
		if got := base64Length(encoded); got != want {
			t.Fatalf("base64Length(%q) = %d, want %d", encoded, got, want)
		}
	}
}

func TestSensitiveKeyMatchDoesNotAllocate(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { defaultRedactor.isSensitive("Access-Token") }); n != 0 {
		t.Fatalf("allocations = %v", n)
	}
}
