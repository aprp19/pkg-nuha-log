package accesslog

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
)

type responseBuffer struct {
	http.ResponseWriter
	buf        bytes.Buffer
	maxBytes   int
	overflow   bool
	written    int64
	statusCode int
}

func newResponseBuffer(w http.ResponseWriter, maxBytes int) *responseBuffer {
	if maxBytes <= 0 {
		maxBytes = defaultMaxCaptureBytes
	}
	return &responseBuffer{
		ResponseWriter: w,
		maxBytes:       maxBytes,
		statusCode:     http.StatusOK,
	}
}

func (b *responseBuffer) Write(p []byte) (int, error) {
	if !b.overflow {
		if b.buf.Len()+len(p) > b.maxBytes {
			// A partial body cannot be redacted reliably, so keep none of it.
			b.overflow = true
			b.buf = bytes.Buffer{}
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	n, err := b.ResponseWriter.Write(p)
	b.written += int64(n)
	return n, err
}

func (b *responseBuffer) WriteHeader(statusCode int) {
	b.statusCode = statusCode
	b.ResponseWriter.WriteHeader(statusCode)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (b *responseBuffer) Unwrap() http.ResponseWriter {
	return b.ResponseWriter
}

// FlushError flushes the underlying writer and reports whether it could.
func (b *responseBuffer) FlushError() error {
	return http.NewResponseController(b.ResponseWriter).Flush()
}

// Flush implements http.Flusher for streaming responses.
func (b *responseBuffer) Flush() {
	_ = b.FlushError()
}

// Hijack implements http.Hijacker for protocol upgrades such as WebSocket.
func (b *responseBuffer) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(b.ResponseWriter).Hijack()
}

// Body returns the captured response.
func (b *responseBuffer) Body() interface{} {
	if b.overflow {
		return omittedBody(reasonOverCaptureLimit)
	}
	return payload(b.buf.Bytes())
}
