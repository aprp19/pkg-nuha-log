package accesslog

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/aprp19/pkg-nuha-log/internal/activityctx"
)

const maxLineMetaBytes = 4096

// LogLine is one log line written while a request was handled.
type LogLine = activityctx.Line

// LogsConfig records the lines written with the logger package on each request.
type LogsConfig struct {
	// Enabled turns capture on. Lines that reach a writer wrapped with
	// logger.CaptureLines, on the request's goroutine, are then sent with its
	// event. Messages are not redacted.
	Enabled bool
	// MaxLines (default 100) and MaxBytes (default 32 KiB) bound one request's
	// lines. The oldest are dropped first.
	MaxLines int
	MaxBytes int
}

func (c *Client) captureLines(ctx context.Context) {
	if !c.logs.Enabled {
		return
	}
	if bag, ok := activityctx.BagFromContext(ctx); ok {
		bag.CaptureLines(orDefaultInt(c.logs.MaxLines, 100), orDefaultInt(c.logs.MaxBytes, 32<<10), c.cleanLineFields)
	}
}

func (c *Client) addLines(event *AccessLogEvent, ctx context.Context) {
	if bag, ok := activityctx.BagFromContext(ctx); ok {
		event.Logs, event.LogsDropped = bag.Lines()
	}
}

func (c *Client) cleanLineFields(fields map[string]interface{}) json.RawMessage {
	cleaned := c.redact.object(fields)
	cutQueries(cleaned)
	data, err := json.Marshal(cleaned)
	if err != nil {
		data = []byte(`{"_omitted":"unserializable"}`)
	}
	if len(data) > maxLineMetaBytes {
		data, _ = json.Marshal(map[string]interface{}{
			"_truncated": true,
			"_raw":       strings.ToValidUTF8(string(data[:maxLineMetaBytes]), ""),
		})
	}
	return data
}

// cutQueries removes query strings from paths and URLs, which may carry secrets.
func cutQueries(value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		for key, item := range v {
			if text, ok := item.(string); ok {
				switch key {
				case "url", "baseURL", "path", "originalUrl":
					v[key], _, _ = strings.Cut(text, "?")
				}
				continue
			}
			cutQueries(item)
		}
	case []interface{}:
		for _, item := range v {
			cutQueries(item)
		}
	}
}

func orDefaultInt(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}
