package accesslog

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
)

func bearerFromAuthorizationHeader(header string) string {
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// tokenFromHeader reads a token from one header value.
func tokenFromHeader(name, value string) string {
	if token := bearerFromAuthorizationHeader(value); token != "" {
		return token
	}
	value = strings.TrimSpace(value)
	if strings.EqualFold(name, "Authorization") || strings.Contains(value, " ") {
		return ""
	}
	return value
}

func (r actorResolver) echoToken(c echo.Context) string {
	for _, name := range r.cfg.TokenHeaders {
		if token := tokenFromHeader(name, c.Request().Header.Get(name)); token != "" {
			return token
		}
	}
	for _, name := range r.cfg.CookieNames {
		cookie, err := c.Cookie(name)
		if err == nil && cookie != nil && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

func (r actorResolver) grpcToken(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	for _, name := range r.cfg.TokenHeaders {
		for _, value := range md.Get(name) {
			if token := tokenFromHeader(name, value); token != "" {
				return token
			}
		}
	}
	return ""
}

// parseJWTClaimsUnverified decodes a token payload for logging only. It must
// never be used for authorization.
func parseJWTClaimsUnverified(token string) map[string]interface{} {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims map[string]interface{}
	if err := jsonUnmarshal(payload, &claims); err != nil {
		return nil
	}
	return claims
}

func (r actorResolver) fromToken(ctx context.Context, token string) Actor {
	if r.cfg.DisableJWT || token == "" {
		return Actor{}
	}
	if r.cfg.ClaimsParser != nil {
		return r.fromClaims(r.cfg.ClaimsParser(ctx, token))
	}
	return r.fromClaims(parseJWTClaimsUnverified(token))
}

func extractBearerTokenFromEcho(c echo.Context) string {
	return defaultActors.echoToken(c)
}

func extractBearerTokenFromGRPC(ctx context.Context) string {
	return defaultActors.grpcToken(ctx)
}

func actorFromJWTToken(tokenString string) Actor {
	return defaultActors.fromToken(context.Background(), tokenString)
}

func actorFromEchoJWT(c echo.Context) Actor {
	return actorFromJWTToken(extractBearerTokenFromEcho(c))
}

func actorFromGRPCJWT(ctx context.Context) Actor {
	return actorFromJWTToken(extractBearerTokenFromGRPC(ctx))
}
