package accesslog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
)

// testNuhaAuthToken builds a JWT with a placeholder signature.
func testNuhaAuthToken(t *testing.T, claims map[string]interface{}) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + encode(payload) + "." + encode([]byte("signature"))
}

func TestActorFromJWTTokenNuhaAuthStyle(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(7),
		"email":  "admin@example.com",
		"name":   "Admin User",
		"exp":    time.Now().Add(time.Hour).Unix(),
	})

	actor := actorFromJWTToken(token)

	if actor.UserID == nil || *actor.UserID != 7 {
		t.Fatalf("user_id = %v, want 7", actor.UserID)
	}
	if actor.UserEmail == nil || *actor.UserEmail != "admin@example.com" {
		t.Fatalf("user_email = %v", actor.UserEmail)
	}
	if actor.UserName == nil || *actor.UserName != "Admin User" {
		t.Fatalf("user_name = %v", actor.UserName)
	}
}

func TestActorFromJWTTokenFloat64UserID(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(42),
		"email":  "user@example.com",
	})

	actor := actorFromJWTToken(token)
	if actor.UserID == nil || *actor.UserID != 42 {
		t.Fatalf("user_id = %v, want 42", actor.UserID)
	}
}

func TestActorFromJWTTokenMissingOrMalformed(t *testing.T) {
	cases := []string{"", "not-a-jwt", "a.b"}
	for _, tc := range cases {
		actor := actorFromJWTToken(tc)
		if actor.UserID != nil || actor.UserEmail != nil || actor.UserName != nil {
			t.Fatalf("actorFromJWTToken(%q) = %+v, want empty actor", tc, actor)
		}
	}
}

func TestExtractBearerTokenFromGRPC(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(9),
		"email":  "grpc@example.com",
		"name":   "GRPC User",
	})

	md := metadata.Pairs("authorization", "Bearer "+token)
	ctx := metadata.NewIncomingContext(context.Background(), md)

	got := extractBearerTokenFromGRPC(ctx)
	if got != token {
		t.Fatalf("extractBearerTokenFromGRPC() token mismatch")
	}

	actor := actorFromGRPCJWT(ctx)
	if actor.UserID == nil || *actor.UserID != 9 {
		t.Fatalf("user_id = %v, want 9", actor.UserID)
	}
	if actor.UserEmail == nil || *actor.UserEmail != "grpc@example.com" {
		t.Fatalf("user_email = %v", actor.UserEmail)
	}
}

func TestExtractBearerTokenFromEchoAuthorization(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(11),
		"email":  "http@example.com",
	})

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	actor := actorFromEchoJWT(c)
	if actor.UserID == nil || *actor.UserID != 11 {
		t.Fatalf("user_id = %v, want 11", actor.UserID)
	}
}

func TestExtractBearerTokenFromEchoSessionCookie(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(12),
		"email":  "cookie@example.com",
	})

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	req.AddCookie(&http.Cookie{Name: "nuha_session", Value: token})
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	actor := actorFromEchoJWT(c)
	if actor.UserID == nil || *actor.UserID != 12 {
		t.Fatalf("user_id = %v, want 12", actor.UserID)
	}
}

func TestCaptureActorFromRequestJWTPrimary(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(99),
		"email":  "jwt-primary@example.com",
		"name":   "JWT Primary",
	})

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set("userID", 1)
	c.Set("email", "context@example.com")

	actor := captureActorFromRequest(c)

	if actor.UserID == nil || *actor.UserID != 99 {
		t.Fatalf("JWT should win over context user_id = %v, want 99", actor.UserID)
	}
	if actor.UserEmail == nil || *actor.UserEmail != "jwt-primary@example.com" {
		t.Fatalf("user_email = %v", actor.UserEmail)
	}
}

func TestDefaultGRPCActorExtractorJWTPrimary(t *testing.T) {
	token := testNuhaAuthToken(t, map[string]interface{}{
		"userID": float64(55),
		"email":  "grpc-default@example.com",
	})

	md := metadata.Pairs("authorization", "Bearer "+token)
	ctx := metadata.NewIncomingContext(context.Background(), md)
	ctx = context.WithValue(ctx, "userID", float64(1))

	actor := defaultGRPCActorExtractor(ctx)

	if actor.UserID == nil || *actor.UserID != 55 {
		t.Fatalf("JWT should win over context user_id = %v, want 55", actor.UserID)
	}
}

func TestBearerFromAuthorizationHeader(t *testing.T) {
	if got := bearerFromAuthorizationHeader("Bearer abc.def.ghi"); got != "abc.def.ghi" {
		t.Fatalf("got %q", got)
	}
	if got := bearerFromAuthorizationHeader("basic abc"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}
