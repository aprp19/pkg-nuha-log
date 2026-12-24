package accesslog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/aprp19/pkg-nuha-log/logger"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
)

var linesOn = ClientConfig{Logs: LogsConfig{Enabled: true}}

// captureGlobal makes zerolog's global logger write through the capture writer,
// as a service does at startup.
func captureGlobal(t *testing.T, out io.Writer, level zerolog.Level) {
	t.Helper()
	previous := log.Logger
	log.Logger = zerolog.New(logger.CaptureLines(out)).Level(level)
	t.Cleanup(func() { log.Logger = previous })
}

// logged runs write inside one request and returns the event and its JSON.
func logged(t *testing.T, cfg ClientConfig, write func()) (AccessLogEvent, string) {
	t.Helper()
	captureGlobal(t, io.Discard, zerolog.InfoLevel)
	c, rec := newTestClient(cfg)
	serve(c, get(), func(ctx echo.Context) error {
		write()
		return ok(ctx)
	})
	return single(t, c, rec)
}

func messages(lines []LogLine) string {
	var out []string
	for _, line := range lines {
		out = append(out, line.Level+":"+line.Message)
	}
	return strings.Join(out, "|")
}

func TestLines_recordedInOrderWithFields(t *testing.T) {
	event, _ := logged(t, linesOn, func() {
		log.Info().Str("table", "users").Int("n", 2).Msg("one")
		log.Warn().Msgf("two %d", 2)
		logger.Error().Err(errors.New("boom")).Msg("three")
	})
	if got := messages(event.Logs); got != "info:one|warn:two 2|error:three" {
		t.Fatalf("lines = %q", got)
	}
	if string(event.Logs[0].Meta) != `{"n":2,"table":"users"}` {
		t.Fatalf("meta = %s", event.Logs[0].Meta)
	}
	if event.Logs[1].Meta != nil || string(event.Logs[2].Meta) != `{"error":"boom"}` || event.Logs[0].Time == "" {
		t.Fatalf("lines = %+v", event.Logs)
	}
}

func TestLines_offByDefault(t *testing.T) {
	event, payload := logged(t, ClientConfig{}, func() { log.Info().Msg("one") })
	if event.Logs != nil || strings.Contains(payload, `"logs`) {
		t.Fatalf("payload = %s", payload)
	}
}

func TestLines_errorCaptureUnchanged(t *testing.T) {
	captureGlobal(t, io.Discard, zerolog.InfoLevel)
	c, rec := newTestClient(linesOn)
	serve(c, get(), func(ctx echo.Context) error {
		log.Info().Str("a", "info-field").Msg("not the error")
		logger.Error().Str("b", "c").Msg("the reason")
		log.Warn().Str("d", "warn-field").Msg("not the error either")
		return ctx.NoContent(500)
	})
	event, _ := single(t, c, rec)
	if event.Error == nil || event.Error.Message != "the reason" || len(event.Error.Context) != 1 {
		t.Fatalf("error = %+v", event.Error)
	}
}

func TestLines_redactedAndQueryCut(t *testing.T) {
	secretMap := map[string]string{"password": "secret1"}
	_, payload := logged(t, linesOn, func() {
		log.Info().Str("token", "secret2").Interface("body", secretMap).Str("url", "http://h/x?key=secret3").Msg("login")
	})
	assertNoSecret(t, payload)
	if strings.Contains(payload, "secret3") || !strings.Contains(payload, "http://h/x") {
		t.Fatalf("payload = %s", payload)
	}
}

func TestLines_valuesTakenWhenLogged(t *testing.T) {
	event, _ := logged(t, linesOn, func() {
		value := map[string]string{"state": "before"}
		log.Info().Interface("v", value).Interface("bad", make(chan int)).Msg("m")
		value["state"] = "after"
	})
	meta := string(event.Logs[0].Meta)
	if !strings.Contains(meta, "before") || !strings.Contains(meta, "marshaling error") {
		t.Fatalf("meta = %s", meta)
	}
}

func TestLines_limits(t *testing.T) {
	event, _ := logged(t, linesOn, func() {
		for i := 1; i <= 105; i++ {
			log.Info().Msgf("n%d", i)
		}
	})
	if len(event.Logs) != 100 || event.Logs[0].Message != "n6" || event.LogsDropped != 5 {
		t.Fatalf("len=%d first=%q dropped=%d", len(event.Logs), event.Logs[0].Message, event.LogsDropped)
	}

	event, _ = logged(t, linesOn, func() {
		for i := 1; i <= 20; i++ {
			log.Info().Msgf("%d %s", i, strings.Repeat("x", 3000))
		}
	})
	data, _ := json.Marshal(event.Logs)
	if len(data) > 32<<10 || len(event.Logs)+event.LogsDropped != 20 || !strings.HasPrefix(event.Logs[len(event.Logs)-1].Message, "20 ") {
		t.Fatalf("bytes=%d lines=%d dropped=%d", len(data), len(event.Logs), event.LogsDropped)
	}

	event, _ = logged(t, linesOn, func() {
		log.Info().Str("blob", strings.Repeat("y", 10_000)).Msg(strings.Repeat("é", 10_000))
	})
	line := event.Logs[0]
	if len(line.Message) > 4096 || !strings.Contains(string(line.Meta), `"_truncated":true`) {
		t.Fatalf("message=%d meta=%.80s", len(line.Message), line.Meta)
	}
}

func TestLines_concurrentRequestsKeepTheirOwn(t *testing.T) {
	captureGlobal(t, io.Discard, zerolog.InfoLevel)
	c, rec := newTestClient(linesOn)
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			serve(c, get(), func(ctx echo.Context) error {
				for j := 0; j < 5; j++ {
					log.Info().Msgf("request %d", i)
				}
				// A goroutine of the handler has no request of its own.
				done := make(chan struct{})
				go func() { log.Info().Msg("background"); close(done) }()
				<-done
				return ok(ctx)
			})
		}()
	}
	wg.Wait()
	shutdown(t, c)
	if len(rec.events) != 30 {
		t.Fatalf("events = %d", len(rec.events))
	}
	for _, event := range rec.events {
		if len(event.Logs) != 5 {
			t.Fatalf("lines = %q", messages(event.Logs))
		}
		for _, line := range event.Logs {
			if line.Message != event.Logs[0].Message {
				t.Fatalf("mixed: %q", messages(event.Logs))
			}
		}
	}
}

func TestLines_gRPC(t *testing.T) {
	captureGlobal(t, io.Discard, zerolog.InfoLevel)
	handler := func(ctx context.Context, _ interface{}) (interface{}, error) {
		log.Info().Msg("in grpc")
		return nil, nil
	}
	c, rec := newTestClient(linesOn)
	_, err := c.UnaryServerInterceptor("m")(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/a.B/C"}, handler)
	if err != nil {
		t.Fatal(err)
	}
	event, _ := single(t, c, rec)
	if messages(event.Logs) != "info:in grpc" {
		t.Fatal(messages(event.Logs))
	}

	c, rec = newTestClient(linesOn)
	err = c.StreamServerInterceptor("m")(nil, fakeStream{}, &grpc.StreamServerInfo{FullMethod: "/a.B/S"}, func(interface{}, grpc.ServerStream) error {
		log.Info().Msg(fmt.Sprint("in stream"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	event, _ = single(t, c, rec)
	if messages(event.Logs) != "info:in stream" {
		t.Fatal(messages(event.Logs))
	}
}

// The service's own output is untouched, and lines below its level are not kept.
func TestLines_followsLoggerAndPassesOutputThrough(t *testing.T) {
	var out, plain bytes.Buffer
	c, rec := newTestClient(linesOn)
	captureGlobal(t, &out, zerolog.WarnLevel)
	serve(c, get(), func(ctx echo.Context) error {
		log.Info().Msg("no")
		log.Warn().Str("password", "secret1").Msg("yes")
		return ok(ctx)
	})
	event, _ := single(t, c, rec)
	if messages(event.Logs) != "warn:yes" {
		t.Fatal(messages(event.Logs))
	}
	direct := zerolog.New(&plain)
	direct.Warn().Str("password", "secret1").Msg("yes")
	if out.String() != plain.String() {
		t.Fatalf("output = %q, want %q", out.String(), plain.String())
	}
}
