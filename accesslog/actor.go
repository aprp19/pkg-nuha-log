package accesslog

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
)

// actorResolver applies an ActorConfig that already has its defaults.
type actorResolver struct {
	cfg ActorConfig
}

var defaultActors = newActorResolver(ActorConfig{})

func newActorResolver(cfg ActorConfig) actorResolver {
	return actorResolver{cfg: cfg.withDefaults()}
}

// captureHTTPActor applies the configured extractors to an Echo request.
func (c *Client) captureHTTPActor(ctx echo.Context) Actor {
	if c.httpExtractor != nil {
		return c.httpExtractor(ctx)
	}
	actor := c.actors.fromEcho(ctx)
	if c.actorExtractor != nil {
		actor = mergeActor(c.actorExtractor(ctx.Request().Context()), actor)
	}
	return actor
}

// identity merges token and middleware values in the configured order.
func (r actorResolver) identity(token, values, claims Actor) Actor {
	if r.cfg.Priority == ActorPriorityContext {
		return mergeActor(mergeActor(values, claims), token)
	}
	return mergeActor(mergeActor(token, values), claims)
}

func (r actorResolver) fromEcho(c echo.Context) Actor {
	actor := r.identity(
		r.fromToken(c.Request().Context(), r.echoToken(c)),
		r.fromValues(echoLookup(c)),
		r.fromClaims(normalizeClaims(echoLookup(c)(r.cfg.ContextKeys.Claims))),
	)

	if actor.TenantHubID == nil {
		if tenant := r.tenantFromHeaders(c.Request().Header.Get); tenant != "" {
			actor.TenantHubID = strPtr(tenant)
		}
	}
	r.headerAttributes(&actor, c.Request().Header.Get)

	return actor
}

func (r actorResolver) fromGRPC(ctx context.Context) Actor {
	actor := r.identity(
		r.fromToken(ctx, r.grpcToken(ctx)),
		r.fromValues(ctx.Value),
		r.fromClaims(normalizeClaims(ctx.Value(r.cfg.ContextKeys.Claims))),
	)

	if md, ok := metadata.FromIncomingContext(ctx); ok {
		get := func(name string) string { return firstMetadata(md, name) }
		if actor.TenantHubID == nil {
			if tenant := r.tenantFromHeaders(get); tenant != "" {
				actor.TenantHubID = strPtr(tenant)
			}
		}
		r.headerAttributes(&actor, get)
	}

	return actor
}

func (r actorResolver) tenantFromHeaders(get func(string) string) string {
	for _, name := range r.cfg.TenantHeaders {
		if value := get(name); value != "" {
			return value
		}
	}
	return ""
}

// echoLookup reads a context key from echo.Context, or from the request context
// when the key is not a string.
func echoLookup(c echo.Context) func(key any) any {
	return func(key any) any {
		if name, ok := key.(string); ok {
			return c.Get(name)
		}
		return c.Request().Context().Value(key)
	}
}

// fromValues reads the values that auth middleware stored.
func (r actorResolver) fromValues(lookup func(key any) any) Actor {
	actor := Actor{}

	if id, ok := parseUserID(lookup(r.cfg.ContextKeys.UserID)); ok {
		actor.UserID = &id
	}
	if email, ok := stringFromValue(lookup(r.cfg.ContextKeys.Email)); ok {
		actor.UserEmail = strPtr(email)
	}
	if name, ok := stringFromValue(lookup(r.cfg.ContextKeys.Name)); ok {
		actor.UserName = strPtr(name)
	}

	if r.cfg.ContextKeys.Tenant != nil {
		if tenant, ok := stringFromValue(lookup(r.cfg.ContextKeys.Tenant)); ok {
			actor.TenantHubID = strPtr(tenant)
		}
	}
	for name, src := range r.cfg.Attributes {
		for _, key := range src.ContextKeys {
			if value, ok := attributeString(lookup(key)); ok {
				actor.setAttribute(name, value)
				break
			}
		}
	}

	return actor
}

// headerAttributes fills attributes that no trusted source has set.
func (r actorResolver) headerAttributes(actor *Actor, get func(string) string) {
	for name, src := range r.cfg.Attributes {
		if _, ok := actor.Attributes[name]; ok {
			continue
		}
		for _, header := range src.Headers {
			if value := get(header); value != "" {
				actor.setAttribute(name, value)
				break
			}
		}
	}
}

func (a *Actor) setAttribute(name, value string) {
	if a.Attributes == nil {
		a.Attributes = map[string]string{}
	}
	a.Attributes[name] = value
}

// attributeString renders a scalar as text. Maps and slices are skipped.
func attributeString(val interface{}) (string, bool) {
	switch v := val.(type) {
	case nil:
		return "", false
	case string:
		return v, v != ""
	case bool, int, int32, int64, uint, uint32, uint64, float32, float64:
		return fmt.Sprint(v), true
	case fmt.Stringer:
		s := v.String()
		return s, s != ""
	default:
		return "", false
	}
}

func (r actorResolver) fromClaims(claims map[string]interface{}) Actor {
	actor := Actor{}
	if claims == nil {
		return actor
	}

	for _, key := range r.cfg.UserIDClaims {
		if id, ok := parseUserID(claims[key]); ok {
			actor.UserID = &id
			break
		}
	}

	first := func(keys []string) *string {
		for _, key := range keys {
			if value, ok := claimString(claims, key); ok {
				return strPtr(value)
			}
		}
		return nil
	}
	actor.UserEmail = first(r.cfg.EmailClaims)
	actor.UserName = first(r.cfg.NameClaims)
	actor.UserUUID = first(r.cfg.UUIDClaims)
	actor.TenantHubID = first(r.cfg.TenantClaims)
	for name, src := range r.cfg.Attributes {
		for _, key := range src.Claims {
			if value, ok := claims[key]; ok {
				if text, ok := attributeString(value); ok {
					actor.setAttribute(name, text)
					break
				}
			}
		}
	}

	return actor
}

func captureActorFromRequest(c echo.Context) Actor {
	return defaultActors.fromEcho(c)
}

func actorFromContextKeys(ctx context.Context) Actor {
	return defaultActors.fromValues(ctx.Value)
}

func actorFromClaims(claims map[string]interface{}) Actor {
	return defaultActors.fromClaims(claims)
}

func tenantHubIDFromMetadata(md metadata.MD) string {
	return defaultActors.tenantFromHeaders(func(name string) string { return firstMetadata(md, name) })
}

func strPtr(s string) *string {
	return &s
}

func mergeActor(base, extra Actor) Actor {
	if base.UserID == nil && extra.UserID != nil {
		base.UserID = extra.UserID
	}
	if base.UserEmail == nil && extra.UserEmail != nil {
		base.UserEmail = extra.UserEmail
	}
	if base.UserUUID == nil && extra.UserUUID != nil {
		base.UserUUID = extra.UserUUID
	}
	if base.UserName == nil && extra.UserName != nil {
		base.UserName = extra.UserName
	}
	if base.CodeHospital == nil && extra.CodeHospital != nil {
		base.CodeHospital = extra.CodeHospital
	}
	if base.ClientKey == nil && extra.ClientKey != nil {
		base.ClientKey = extra.ClientKey
	}
	if base.TenantHubID == nil && extra.TenantHubID != nil {
		base.TenantHubID = extra.TenantHubID
	}
	if len(extra.Attributes) > 0 {
		merged := make(map[string]string, len(base.Attributes)+len(extra.Attributes))
		for k, v := range extra.Attributes {
			merged[k] = v
		}
		for k, v := range base.Attributes { // base wins
			merged[k] = v
		}
		base.Attributes = merged
	}
	return base
}

// parseUserID accepts numbers and strings that are entirely numeric, so a UUID
// is never mistaken for a user ID.
func parseUserID(val interface{}) (int, bool) {
	switch v := val.(type) {
	case nil:
		return 0, false
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		id, err := strconv.Atoi(strings.TrimSpace(v))
		return id, err == nil
	case fmt.Stringer:
		return parseUserID(v.String())
	default:
		return 0, false
	}
}

func stringFromValue(val interface{}) (string, bool) {
	if s, ok := val.(string); ok && s != "" {
		return s, true
	}
	return "", false
}

func claimString(claims map[string]interface{}, key string) (string, bool) {
	val, ok := claims[key]
	if !ok || val == nil {
		return "", false
	}
	if s, ok := val.(string); ok && s != "" {
		return s, true
	}
	s := fmt.Sprint(val)
	if s != "" && s != "<nil>" {
		return s, true
	}
	return "", false
}

func normalizeClaims(val interface{}) map[string]interface{} {
	if val == nil {
		return nil
	}
	if claims, ok := val.(map[string]interface{}); ok {
		return claims
	}

	data, err := jsonMarshal(val)
	if err != nil {
		return nil
	}

	var claims map[string]interface{}
	if err := jsonUnmarshal(data, &claims); err != nil {
		return nil
	}
	return claims
}
