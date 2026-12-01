package accesslog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
)

// The benchmarks measure capture only: no destination is configured.

func benchRows() []interface{} {
	rows := make([]interface{}, 50)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id": float64(i), "name": "Jane Doe " + strconv.Itoa(i),
			"email": "jane@example.com", "access_token": "x", "active": true,
		}
	}
	return rows
}

func BenchmarkHTTP(b *testing.B) { benchHTTP(b, ClientConfig{ServiceName: "bench"}) }

func benchHTTP(b *testing.B, cfg ClientConfig) {
	zerolog.SetGlobalLevel(zerolog.Disabled)
	defer zerolog.SetGlobalLevel(zerolog.TraceLevel)

	e := echo.New()
	response := map[string]interface{}{"success": true, "data": benchRows()}
	handler := NewClient(cfg).Wrap("m", func(c echo.Context) error {
		return c.JSON(http.StatusOK, response)
	})
	body := `{"email":"jane@example.com","password":"x","client_key":"k"}`

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/users?page=1", strings.NewReader(body))
		if err := handler(e.NewContext(req, httptest.NewRecorder())); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGRPC(b *testing.B) { benchGRPC(b, ClientConfig{ServiceName: "bench"}) }

func benchGRPC(b *testing.B, cfg ClientConfig) {
	zerolog.SetGlobalLevel(zerolog.Disabled)
	defer zerolog.SetGlobalLevel(zerolog.TraceLevel)

	message, err := structpb.NewStruct(map[string]interface{}{"success": true, "data": benchRows()})
	if err != nil {
		b.Fatal(err)
	}
	interceptor := NewClient(cfg).UnaryServerInterceptor("m")
	info := &grpc.UnaryServerInfo{FullMethod: "/a.B/C"}
	handler := func(context.Context, interface{}) (interface{}, error) { return message, nil }

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := interceptor(context.Background(), message, info, handler); err != nil {
			b.Fatal(err)
		}
	}
}
