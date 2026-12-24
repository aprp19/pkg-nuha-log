package activityctx

import (
	"context"
	"sync"
)

type errorBagKey struct{}

// ErrorBag holds error log details captured during a request. It is safe for
// concurrent use because a request may fan out to several goroutines.
type ErrorBag struct {
	mu      sync.Mutex
	message string
	fields  map[string]interface{}
	lines   *lineBuffer
}

// SetMessage stores the human-readable failure reason.
func (b *ErrorBag) SetMessage(message string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.message = message
}

// Message returns the stored failure reason.
func (b *ErrorBag) Message() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.message
}

// SetField stores one structured context field.
func (b *ErrorBag) SetField(key string, value interface{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fields == nil {
		b.fields = make(map[string]interface{})
	}
	b.fields[key] = value
}

// Fields returns a copy of the stored context fields.
func (b *ErrorBag) Fields() map[string]interface{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]interface{}, len(b.fields))
	for key, value := range b.fields {
		out[key] = value
	}
	return out
}

// WithErrorBag attaches a mutable error bag to ctx.
func WithErrorBag(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := BagFromContext(ctx); ok {
		return ctx
	}
	return context.WithValue(ctx, errorBagKey{}, &ErrorBag{})
}

// BagFromContext returns the error bag attached to ctx.
func BagFromContext(ctx context.Context) (*ErrorBag, bool) {
	if ctx == nil {
		return nil, false
	}
	bag, ok := ctx.Value(errorBagKey{}).(*ErrorBag)
	return bag, ok && bag != nil
}

// CurrentBag returns the error bag for the active request scope, if any.
func CurrentBag() (*ErrorBag, bool) {
	return BagFromContext(Current())
}

// CaptureErrorLog stores message and structured fields from logger.Error().Msg().
func CaptureErrorLog(message string, fields map[string]interface{}) {
	bag, ok := CurrentBag()
	if !ok {
		return
	}
	if message != "" {
		bag.SetMessage(message)
	}
	for key, value := range fields {
		if key != "" {
			bag.SetField(key, value)
		}
	}
}
