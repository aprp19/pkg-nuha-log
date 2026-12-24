package logger

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/aprp19/pkg-nuha-log/internal/activityctx"
	"github.com/rs/zerolog"
)

// CaptureLines wraps a zerolog writer so that what is logged while a request is
// handled is also recorded on its access log event, when the access log client
// has Logs enabled. Output to w is unchanged. Use it once, at startup:
//
//	log.Logger = log.Output(logger.CaptureLines(zerolog.ConsoleWriter{Out: os.Stderr}))
func CaptureLines(w io.Writer) zerolog.LevelWriter {
	out, ok := w.(zerolog.LevelWriter)
	if !ok {
		out = zerolog.LevelWriterAdapter{Writer: w}
	}
	return lineWriter{out}
}

type lineWriter struct{ out zerolog.LevelWriter }

func (w lineWriter) Write(p []byte) (int, error) {
	record(zerolog.NoLevel, p)
	return w.out.Write(p)
}

// zerolog calls this synchronously from Msg, on the goroutine that logs.
func (w lineWriter) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	record(level, p)
	return w.out.WriteLevel(level, p)
}

func record(level zerolog.Level, p []byte) {
	// p is reused by zerolog, so it is decoded before returning.
	var fields map[string]interface{}
	activityctx.CaptureLine(func() (string, string, map[string]interface{}, bool) {
		decoder := json.NewDecoder(bytes.NewReader(p))
		decoder.UseNumber()
		if decoder.Decode(&fields) != nil {
			return "", "", nil, false
		}
		message, _ := fields[zerolog.MessageFieldName].(string)
		delete(fields, zerolog.MessageFieldName)
		delete(fields, zerolog.LevelFieldName)
		delete(fields, zerolog.TimestampFieldName)
		return level.String(), message, fields, true
	})
}
