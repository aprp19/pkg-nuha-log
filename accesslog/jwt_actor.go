package accesslog

import (
	"context"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"google.golang.org/grpc/metadata"
)

var sessionCookieNames = []string{"nuha_session", "session"}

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

func extractBearerTokenFromEcho(c echo.Context) string {
	if token := bearerFromAuthorizationHeader(c.Request().Header.Get("Authorization")); token != "" {
		return token
	}
	for _, name := range sessionCookieNames {
		cookie, err := c.Cookie(name)
		if err == nil && cookie != nil && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

func extractBearerTokenFromGRPC(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	for _, key := range []string{"authorization", "Authorization"} {
		for _, val := range md.Get(key) {
			if token := bearerFromAuthorizationHeader(val); token != "" {
				return token
			}
		}
	}
	return ""
}

func parseJWTClaimsUnverified(tokenString string) map[string]interface{} {
	if tokenString == "" {
		return nil
	}

	parser := jwt.NewParser()
	token, _, err := parser.ParseUnverified(tokenString, jwt.MapClaims{})
	if err != nil {
		return nil
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil
	}

	result := make(map[string]interface{}, len(claims))
	for k, v := range claims {
		result[k] = v
	}
	return result
}

func actorFromJWTToken(tokenString string) Actor {
	return actorFromClaims(parseJWTClaimsUnverified(tokenString))
}

func actorFromEchoJWT(c echo.Context) Actor {
	return actorFromJWTToken(extractBearerTokenFromEcho(c))
}

func actorFromGRPCJWT(ctx context.Context) Actor {
	return actorFromJWTToken(extractBearerTokenFromGRPC(ctx))
}
