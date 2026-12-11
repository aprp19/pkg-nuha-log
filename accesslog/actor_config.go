package accesslog

import "context"

// ActorPriority orders the sources of actor identity.
type ActorPriority int

const (
	// ActorPriorityJWT prefers token claims over values set by auth middleware.
	// It is the default.
	ActorPriorityJWT ActorPriority = iota
	// ActorPriorityContext prefers values set by auth middleware and uses the
	// token only to fill gaps. Prefer it when requests can carry tokens that
	// nothing has verified.
	ActorPriorityContext
)

// ContextKeys names the context values written by auth middleware. HTTP reads
// string keys from echo.Context; gRPC reads them from context.Context, where a
// typed key may be used.
type ContextKeys struct {
	UserID interface{} // default "userID"
	Email  interface{} // default "email"
	Name   interface{} // default "name"
	Claims interface{} // default "claims"
	// Tenant names the value that holds the verified tenant (default none).
	// Prefer it over TenantHeaders, which a client controls.
	Tenant interface{}
}

// AttributeSource says where one Actor attribute comes from. Sources are tried
// in this order: token claims, the claims map set by auth middleware, context
// keys, then headers. Headers are set by clients, so treat them as hints.
type AttributeSource struct {
	Claims      []string
	ContextKeys []interface{}
	Headers     []string
}

// ActorConfig adjusts the default actor extraction. For every list, nil keeps
// the default and an empty, non-nil slice turns that lookup off.
type ActorConfig struct {
	Priority ActorPriority

	// DisableJWT stops reading identity from tokens.
	DisableJWT bool
	// TokenHeaders are HTTP headers or gRPC metadata keys that may hold a token
	// (default "Authorization"). Authorization needs the Bearer scheme; other
	// headers may also hold the bare token.
	TokenHeaders []string
	// CookieNames may hold a token on HTTP (default "nuha_session", "session").
	CookieNames []string
	// ClaimsParser returns the claims of a token. It replaces the default, which
	// decodes a JWT without verifying it. Use it to verify signatures or to read
	// other token formats. Return nil to ignore a token.
	ClaimsParser func(ctx context.Context, token string) map[string]interface{}

	UserIDClaims []string // default "userID", "sub", "id", "user_id"
	EmailClaims  []string // default "email"
	NameClaims   []string // default "name", "Name", "username"
	// UUIDClaims fill user_uuid, for applications with non-numeric user IDs.
	UUIDClaims []string // default none
	// TenantClaims fill tenant_hub_id when no tenant header is present.
	TenantClaims []string // default none

	ContextKeys ContextKeys

	// TenantHeaders fill tenant_hub_id when no verified source (claim, context key,
	// TenantResolver) has set it (default "tenant-hub-id", "x-tenant-hub-id",
	// "x-tenant-id"). Clients control headers, so treat the value as a hint.
	TenantHeaders []string

	// Attributes fill Actor.Attributes, keyed by the attribute name that is
	// stored on the event. Use it for anything the fixed fields do not cover.
	Attributes map[string]AttributeSource
}

func orDefault(values []string, defaults ...string) []string {
	if values == nil {
		return defaults
	}
	return values
}

func (cfg ActorConfig) withDefaults() ActorConfig {
	cfg.TokenHeaders = orDefault(cfg.TokenHeaders, "Authorization")
	cfg.CookieNames = orDefault(cfg.CookieNames, "nuha_session", "session")
	cfg.UserIDClaims = orDefault(cfg.UserIDClaims, "userID", "sub", "id", "user_id", "iduser")
	cfg.EmailClaims = orDefault(cfg.EmailClaims, "email")
	cfg.NameClaims = orDefault(cfg.NameClaims, "name", "Name", "username")
	cfg.TenantHeaders = orDefault(cfg.TenantHeaders, "tenant-hub-id", "x-tenant-hub-id", "x-tenant-id")

	if cfg.ContextKeys.UserID == nil {
		cfg.ContextKeys.UserID = "userID"
	}
	if cfg.ContextKeys.Email == nil {
		cfg.ContextKeys.Email = "email"
	}
	if cfg.ContextKeys.Name == nil {
		cfg.ContextKeys.Name = "name"
	}
	if cfg.ContextKeys.Claims == nil {
		cfg.ContextKeys.Claims = "claims"
	}
	return cfg
}
