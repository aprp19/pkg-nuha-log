package logger

import (
	"fmt"
	"time"

	"github.com/aprp19/pkg-nuha-log/internal/activityctx"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Event wraps zerolog.Event and captures Error-level logs for access log events.
type Event struct {
	inner  *zerolog.Event
	fields map[string]interface{}
}

// Error starts an error-level log event wired for access log auto-capture.
func Error() *Event {
	return &Event{
		inner:  log.Error(),
		fields: make(map[string]interface{}),
	}
}

func (e *Event) Str(key, val string) *Event {
	e.inner = e.inner.Str(key, val)
	if key != "" {
		e.fields[key] = val
	}
	return e
}

func (e *Event) Int(key string, val int) *Event {
	e.inner = e.inner.Int(key, val)
	if key != "" {
		e.fields[key] = val
	}
	return e
}

func (e *Event) Int64(key string, val int64) *Event {
	e.inner = e.inner.Int64(key, val)
	if key != "" {
		e.fields[key] = val
	}
	return e
}

func (e *Event) Bool(key string, val bool) *Event {
	e.inner = e.inner.Bool(key, val)
	if key != "" {
		e.fields[key] = val
	}
	return e
}

func (e *Event) Err(err error) *Event {
	e.inner = e.inner.Err(err)
	return e
}

func (e *Event) Interface(key string, val interface{}) *Event {
	e.inner = e.inner.Interface(key, val)
	if key != "" {
		e.fields[key] = val
	}
	return e
}

// Uint adds an unsigned integer field.
func (e *Event) Uint(key string, val uint) *Event {
	e.inner = e.inner.Uint(key, val)
	return e.capture(key, val)
}

// Float64 adds a floating point field.
func (e *Event) Float64(key string, val float64) *Event {
	e.inner = e.inner.Float64(key, val)
	return e.capture(key, val)
}

// Strs adds a string slice field.
func (e *Event) Strs(key string, val []string) *Event {
	e.inner = e.inner.Strs(key, val)
	return e.capture(key, val)
}

// Dur adds a duration field.
func (e *Event) Dur(key string, val time.Duration) *Event {
	e.inner = e.inner.Dur(key, val)
	return e.capture(key, val.String())
}

// Any is an alias for Interface.
func (e *Event) Any(key string, val interface{}) *Event {
	return e.Interface(key, val)
}

func (e *Event) capture(key string, val interface{}) *Event {
	if key != "" {
		e.fields[key] = val
	}
	return e
}

// Msgf formats the message, captures it and writes the log entry.
func (e *Event) Msgf(format string, args ...interface{}) {
	e.Msg(fmt.Sprintf(format, args...))
}

// Send writes the log entry without a message.
func (e *Event) Send() {
	e.Msg("")
}

// Msg captures the message and fields, then writes the log entry.
func (e *Event) Msg(msg string) {
	activityctx.CaptureErrorLog(msg, e.fields)
	e.inner.Msg(msg)
}
