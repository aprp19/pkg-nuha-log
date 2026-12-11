package accesslog

import (
	"context"
	"google.golang.org/grpc"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestActorAttributesAndTenantOrder(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"iduser": 12, "nik_pegawai": "06.01.25.0585", "kode_role": "HRD", "id_perusahaan": 3,
	})
	cfg := ActorConfig{
		TokenHeaders: []string{"token"},
		ContextKeys:  ContextKeys{Tenant: "tenant_id"},
		Attributes: map[string]AttributeSource{
			"nik":     {Claims: []string{"nik_pegawai"}},
			"role":    {Claims: []string{"kode_role"}},
			"company": {Claims: []string{"id_perusahaan"}},
			"site":    {Headers: []string{"x-site"}},
			"shift":   {ContextKeys: []interface{}{"shift"}},
		},
	}
	c, rec := newTestClient(ClientConfig{Actor: cfg})
	req := get()
	req.Header.Set("token", token)
	req.Header.Set("x-tenant-id", "spoofed")
	req.Header.Set("x-site", "rs-1")
	serve(c, req, func(e echo.Context) error {
		e.Set("tenant_id", "verified")
		e.Set("shift", "night")
		return ok(e)
	})
	event, _ := single(t, c, rec)
	a := event.Actor
	if *a.UserID != 12 || *a.TenantHubID != "verified" {
		t.Fatalf("actor = %+v", a)
	}
	want := map[string]string{"nik": "06.01.25.0585", "role": "HRD", "company": "3", "site": "rs-1", "shift": "night"}
	for k, v := range want {
		if a.Attributes[k] != v {
			t.Fatalf("attribute %s = %q, want %q (%v)", k, a.Attributes[k], v, a.Attributes)
		}
	}
}

func TestTenantHeaderOnlyFillsGaps(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	req := get()
	req.Header.Set("x-tenant-id", "from-header")
	serve(c, req, ok)
	event, _ := single(t, c, rec)
	if event.Actor.TenantHubID == nil || *event.Actor.TenantHubID != "from-header" {
		t.Fatalf("actor = %+v", event.Actor)
	}
}

func TestHandlerNameForMiddlewareUse(t *testing.T) {
	c, rec := newTestClient(ClientConfig{})
	e := echo.New()
	e.Use(c.GroupWrapper("gateway"))
	e.GET("/users/:id", namedHandler)
	e.GET("/anon", func(ctx echo.Context) error { return ctx.NoContent(http.StatusOK) })
	for _, path := range []string{"/users/1", "/anon"} {
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	shutdown(t, c)
	if len(rec.events) != 2 {
		t.Fatalf("events = %d", len(rec.events))
	}
	got := map[string]bool{rec.events[0].Handler: true, rec.events[1].Handler: true}
	if !got["namedHandler"] || !got["GET /anon"] {
		t.Fatalf("handlers = %v", got)
	}
}

func namedHandler(ctx echo.Context) error { return ctx.NoContent(http.StatusOK) }

func TestAnonymousName(t *testing.T) {
	for name, want := range map[string]bool{"func1": true, "func1.2": true, "glob..func3": true, "": true, "Login": false, "funcs": false, "function1": false} {
		if anonymousName(name) != want {
			t.Fatalf("anonymousName(%q) != %v", name, want)
		}
	}
}

func TestResolversSeeGRPCMessage(t *testing.T) {
	type msg struct{ Tenant string }
	var seen any
	c, rec := newTestClient(ClientConfig{
		TenantResolver: func(i RequestInfo) string {
			seen = i.Request
			if m, ok := i.Request.(*msg); ok {
				return m.Tenant
			}
			return ""
		},
		AttributeResolver: func(RequestInfo) map[string]string { return map[string]string{"site": "rs-9"} },
	})
	_, err := c.UnaryServerInterceptor("m")(context.Background(), &msg{Tenant: "t-1"},
		&grpc.UnaryServerInfo{FullMethod: "/svc/Do"},
		func(context.Context, any) (any, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	event, _ := single(t, c, rec)
	if seen == nil || *event.Actor.TenantHubID != "t-1" || event.Actor.Attributes["site"] != "rs-9" {
		t.Fatalf("actor = %+v", event.Actor)
	}
}
