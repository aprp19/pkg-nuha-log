package accesslog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/aprp19/pkg-nuha-log/logger"
)

type senderFunc func(context.Context, AccessLogEvent) error

func (f senderFunc) Send(ctx context.Context, event AccessLogEvent) error { return f(ctx, event) }

type recorder struct {
	mu     sync.Mutex
	events []AccessLogEvent
}

func (r *recorder) Send(_ context.Context, event AccessLogEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	return nil
}

func newTestClient(cfg ClientConfig) (*Client, *recorder) {
	rec := &recorder{}
	cfg.ServiceName = "test"
	cfg.Sender = rec
	return NewClient(cfg), rec
}

// single drains the client and returns its only event with that event's JSON.
func single(t *testing.T, c *Client, rec *recorder) (AccessLogEvent, string) {
	t.Helper()
	shutdown(t, c)
	if len(rec.events) != 1 {
		t.Fatalf("events = %d, want 1", len(rec.events))
	}
	data, err := json.Marshal(rec.events[0])
	if err != nil {
		t.Fatal(err)
	}
	return rec.events[0], string(data)
}

func shutdown(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

// serve runs one request through the wrapper and returns any panic value.
func serve(c *Client, req *http.Request, h echo.HandlerFunc) (panicked interface{}) {
	defer func() { panicked = recover() }()
	ctx := echo.New().NewContext(req, httptest.NewRecorder())
	_ = c.Wrap("m", h)(ctx)
	return nil
}

func get() *http.Request { return httptest.NewRequest(http.MethodGet, "/x", nil) }

func post(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
}

func ok(c echo.Context) error { return c.NoContent(http.StatusOK) }

func assertNoSecret(t *testing.T, payload string) {
	t.Helper()
	if strings.Contains(payload, "SECRET") {
		t.Fatalf("secret leaked: %s", payload)
	}
}

func TestRedaction_truncatedBodies(t *testing.T) {
	pad := strings.Repeat("a", 500)

	t.Run("http", func(t *testing.T) {
		c, rec := newTestClient(ClientConfig{MaxResponseBytes: 100})
		serve(c, post(`{"password":"SECRET","pad":"`+pad+`"}`), func(e echo.Context) error {
			return e.JSONBlob(200, []byte(`{"access_token":"SECRET","pad":"`+pad+`"}`))
		})
		_, payload := single(t, c, rec)
		assertNoSecret(t, payload)
		if !strings.Contains(payload, `"_truncated":true`) {
			t.Fatalf("expected truncation: %s", payload)
		}
	})

	t.Run("over capture limit", func(t *testing.T) {
		c, rec := newTestClient(ClientConfig{
			MaxResponseBytes: 50,
			Capture:          CaptureConfig{MaxCaptureBytes: 100},
		})
		body := `{"password":"SECRET","pad":"` + pad + `"}`
		serve(c, post(body), func(e echo.Context) error {
			got, err := io.ReadAll(e.Request().Body)
			if err != nil || string(got) != body {
				t.Errorf("handler body changed: %d bytes, err %v", len(got), err)
			}
			return e.JSONBlob(200, []byte(body))
		})
		_, payload := single(t, c, rec)
		assertNoSecret(t, payload)
		if !strings.Contains(payload, reasonOverCaptureLimit) {
			t.Fatalf("expected omission marker: %s", payload)
		}
	})

	t.Run("grpc", func(t *testing.T) {
		c, rec := newTestClient(ClientConfig{MaxResponseBytes: 100})
		msg, err := structpb.NewStruct(map[string]interface{}{"password": "SECRET", "pad": pad})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.UnaryServerInterceptor("m")(context.Background(), msg,
			&grpc.UnaryServerInfo{FullMethod: "/a/B"},
			func(context.Context, interface{}) (interface{}, error) { return msg, nil })
		_, payload := single(t, c, rec)
		assertNoSecret(t, payload)
	})
}

func TestRedaction_keysStructsAndExtensions(t *testing.T) {
	c, rec := newTestClient(ClientConfig{
		RedactKeys:  []string{"nik"},
		RedactMatch: func(key string) bool { return strings.HasSuffix(key, "_hidden") },
	})
	req := post(`{"newPassword":"SECRET1","client_secret":"SECRET2","nik":"SECRET3","a_hidden":"SECRET4"}`)
	serve(c, req, func(echo.Context) error {
		logger.Error().Interface("req", struct {
			Password string `json:"password"`
			NIK      string `json:"nik"`
		}{"SECRET5", "SECRET6"}).Any("typed", map[string]string{"api-key": "SECRET7"}).Msg("failed")
		return errors.New("boom")
	})
	_, payload := single(t, c, rec)
	assertNoSecret(t, payload)
}

func TestPanicIsLoggedAndRaised(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	if got := serve(c, get(), func(echo.Context) error { panic("kaboom") }); got != "kaboom" {
		t.Fatalf("panic = %v", got)
	}
	event, _ := single(t, c, rec)
	if event.StatusCode != 500 || event.Error == nil || event.Error.Cause != "panic: kaboom" {
		t.Fatalf("event = %+v", event)
	}
}

func TestGRPCPanicIsLoggedAndRaised(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	var got interface{}
	func() {
		defer func() { got = recover() }()
		_, _ = c.UnaryServerInterceptor("m")(context.Background(), nil,
			&grpc.UnaryServerInfo{FullMethod: "/a/B"},
			func(context.Context, interface{}) (interface{}, error) { panic("kaboom") })
	}()
	if got != "kaboom" {
		t.Fatalf("panic = %v", got)
	}
	if event, _ := single(t, c, rec); event.StatusCode != 500 {
		t.Fatalf("status = %d", event.StatusCode)
	}
}

func TestFlushWorksThroughWrapper(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	if got := serve(c, get(), func(e echo.Context) error {
		e.Response().Flush()
		return nil
	}); got != nil {
		t.Fatalf("flush panicked: %v", got)
	}
	single(t, c, rec)
}

type fakeStream struct{ grpc.ServerStream }

func (fakeStream) Context() context.Context { return context.Background() }

func TestStreamContextCarriesTraceAndErrors(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	_ = c.StreamServerInterceptor("m")(nil, fakeStream{}, &grpc.StreamServerInfo{FullMethod: "/a/S"},
		func(_ interface{}, ss grpc.ServerStream) error {
			done := make(chan struct{})
			go func() {
				defer close(done)
				SetErrorMessageContext(ss.Context(), "explicit")
				if _, found := metadata.FromOutgoingContext(InjectGRPCOutgoing(ss.Context())); !found {
					t.Error("expected traceparent from stream context")
				}
			}()
			<-done
			return errors.New("boom")
		})
	event, _ := single(t, c, rec)
	if event.Error == nil || event.Error.Message != "explicit" {
		t.Fatalf("error = %+v", event.Error)
	}
}

func TestConcurrentErrorContext(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	serve(c, get(), func(e echo.Context) error {
		var wg sync.WaitGroup
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				SetErrorContextContext(e.Request().Context(), "k", "v")
			}()
		}
		wg.Wait()
		return errors.New("boom")
	})
	if event, _ := single(t, c, rec); event.Error.Context["k"] != "v" {
		t.Fatalf("context = %v", event.Error.Context)
	}
}

func TestUUIDIsNotAUserID(t *testing.T) {
	if id, found := parseUserID("550e8400-e29b-41d4-a716-446655440000"); found {
		t.Fatalf("parsed UUID as %d", id)
	}
}

func TestSource(t *testing.T) {
	c, rec := newTestClient(ClientConfig{Source: Source{
		Environment: "production", Deployment: DeploymentOnPremise, InstanceID: "site-1",
	}})
	serve(c, get(), ok)
	event, payload := single(t, c, rec)
	if event.Source == nil || event.Source.InstanceID != "site-1" || event.Source.Host == "" {
		t.Fatalf("source = %+v", event.Source)
	}
	if !strings.Contains(payload, `"deployment":"onpremise"`) {
		t.Fatalf("payload = %s", payload)
	}

	c, rec = newTestClient(ClientConfig{})
	serve(c, get(), ok)
	if _, payload = single(t, c, rec); strings.Contains(payload, `"source"`) {
		t.Fatalf("source must be omitted when unset: %s", payload)
	}
}

func TestSkipCaptureAndDisabled(t *testing.T) {
	c, rec := newTestClient(ClientConfig{Skip: func(r RequestInfo) bool { return r.Path == "/x" }})
	serve(c, get(), ok)
	shutdown(t, c)
	if len(rec.events) != 0 {
		t.Fatal("expected skipped request")
	}

	c, rec = newTestClient(ClientConfig{Disabled: true})
	serve(c, get(), ok)
	shutdown(t, c)
	if len(rec.events) != 0 {
		t.Fatal("expected no events when disabled")
	}

	c, rec = newTestClient(ClientConfig{Capture: CaptureConfig{
		DisableRequestBody: true, DisableResponseBody: true,
	}})
	serve(c, post(`{"a":1}`), func(e echo.Context) error {
		return e.JSON(200, map[string]interface{}{"ok": true})
	})
	event, _ := single(t, c, rec)
	if event.ResponseBody != nil || event.RequestParams["body"] != nil {
		t.Fatalf("bodies recorded: %+v", event)
	}
}

func TestActorConfig(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{"uid": "7", "sub": "abc-def", "org": "tenant-9"})
	authed := func(e echo.Context) error {
		e.Set("account", 99)
		return ok(e)
	}
	run := func(cfg ClientConfig) Actor {
		c, rec := newTestClient(cfg)
		req := get()
		req.Header.Set("X-Auth-Token", token)
		serve(c, req, authed)
		event, _ := single(t, c, rec)
		return event.Actor
	}
	base := ActorConfig{
		TokenHeaders: []string{"X-Auth-Token"},
		UserIDClaims: []string{"uid"},
		UUIDClaims:   []string{"sub"},
		TenantClaims: []string{"org"},
		ContextKeys:  ContextKeys{UserID: "account"},
	}

	actor := run(ClientConfig{Actor: base})
	if *actor.UserID != 7 || *actor.UserUUID != "abc-def" || *actor.TenantHubID != "tenant-9" {
		t.Fatalf("actor = %+v", actor)
	}

	contextFirst := base
	contextFirst.Priority = ActorPriorityContext
	if actor = run(ClientConfig{Actor: contextFirst}); *actor.UserID != 99 {
		t.Fatalf("user_id = %d, want 99", *actor.UserID)
	}

	noJWT := base
	noJWT.DisableJWT = true
	if actor = run(ClientConfig{Actor: noJWT}); *actor.UserID != 99 || actor.UserUUID != nil {
		t.Fatalf("actor = %+v", actor)
	}

	rejecting := base
	rejecting.ClaimsParser = func(context.Context, string) map[string]interface{} { return nil }
	if actor = run(ClientConfig{Actor: rejecting}); *actor.UserID != 99 {
		t.Fatalf("actor = %+v", actor)
	}

	actor = run(ClientConfig{Actor: base, TenantResolver: func(RequestInfo) string { return "resolved" }})
	if *actor.TenantHubID != "resolved" {
		t.Fatalf("tenant = %s", *actor.TenantHubID)
	}
}

func TestActorExtractorsOnHTTP(t *testing.T) {
	email := "custom@x"
	for name, cfg := range map[string]ClientConfig{
		"shared": {ActorExtractor: func(context.Context) Actor { return Actor{UserEmail: &email} }},
		"http":   {HTTPActorExtractor: func(echo.Context) Actor { return Actor{UserEmail: &email} }},
	} {
		c, rec := newTestClient(cfg)
		serve(c, get(), ok)
		event, _ := single(t, c, rec)
		if event.Actor.UserEmail == nil || *event.Actor.UserEmail != email {
			t.Fatalf("%s: actor = %+v", name, event.Actor)
		}
	}
}

func TestHTTPSenderRetries(t *testing.T) {
	for _, tt := range []struct {
		name     string
		statuses []int
		calls    int
		failed   bool
	}{
		{"recovers", []int{503, 429, 202}, 3, false},
		{"gives up", []int{500, 500, 500, 500}, 3, true},
		{"client error is permanent", []int{400}, 1, true},
	} {
		var mu sync.Mutex
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if r.URL.Path != "/v2/logs" || r.Header.Get("X-Key") != "k" || r.Header.Get("X-Site") != "s" {
				t.Errorf("request = %s %v", r.URL.Path, r.Header)
			}
			w.WriteHeader(tt.statuses[min(calls, len(tt.statuses)-1)])
			calls++
		}))

		finished := make(chan error, 1)
		c := NewClient(ClientConfig{
			ServiceName: "test", IngestionURL: server.URL, IngestPath: "/v2/logs",
			IngestAPIKey: "k", IngestKeyHeader: "X-Key", Headers: map[string]string{"X-Site": "s"},
			MaxRetries: 2, RetryBackoff: time.Millisecond,
			OnError: func(err error, _ AccessLogEvent) { finished <- err },
		})
		serve(c, get(), ok)

		var failure error
		if tt.failed {
			select {
			case failure = <-finished:
			case <-time.After(2 * time.Second):
				t.Fatalf("%s: no failure reported", tt.name)
			}
		} else {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				n := calls
				mu.Unlock()
				if n >= tt.calls {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		shutdown(t, c)
		server.Close()
		if calls != tt.calls || (failure != nil) != tt.failed {
			t.Fatalf("%s: calls = %d, err = %v", tt.name, calls, failure)
		}
	}
}

func TestQueueFullAndShutdownTimeout(t *testing.T) {
	var mu sync.Mutex
	var reported []error
	c := NewClient(ClientConfig{
		ServiceName: "test", QueueSize: 1, Workers: 1, MaxRetries: -1,
		Sender: senderFunc(func(ctx context.Context, _ AccessLogEvent) error {
			<-ctx.Done()
			return ctx.Err()
		}),
		OnError: func(err error, _ AccessLogEvent) {
			mu.Lock()
			defer mu.Unlock()
			reported = append(reported, err)
		},
	})
	for i := 0; i < 5; i++ {
		serve(c, get(), ok)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v", err)
	}
	serve(c, get(), ok)

	mu.Lock()
	defer mu.Unlock()
	var full, closed bool
	for _, err := range reported {
		full = full || errors.Is(err, ErrQueueFull)
		closed = closed || errors.Is(err, ErrClientClosed)
	}
	if !full || !closed {
		t.Fatalf("reported = %v", reported)
	}
}
