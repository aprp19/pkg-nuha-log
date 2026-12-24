package activityctx

import (
	"encoding/json"
	"strings"
	"time"
)

const maxMessageBytes = 4096

// Line is one log line written while a request was handled.
type Line struct {
	Time    string          `json:"time"`
	Level   string          `json:"level"`
	Message string          `json:"message"`
	Meta    json.RawMessage `json:"meta,omitempty"`
}

// lineBuffer keeps the newest lines of one request within its limits.
type lineBuffer struct {
	maxLines, maxBytes int
	// clean turns a line's fields into the redacted JSON that is stored.
	clean   func(map[string]interface{}) json.RawMessage
	lines   []Line
	sizes   []int
	bytes   int
	dropped int
}

// CaptureLines turns on line capture for this request. It is off until called.
func (b *ErrorBag) CaptureLines(maxLines, maxBytes int, clean func(map[string]interface{}) json.RawMessage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lines == nil {
		b.lines = &lineBuffer{maxLines: maxLines, maxBytes: maxBytes, clean: clean}
	}
}

// Lines returns a copy of the captured lines and how many were dropped.
func (b *ErrorBag) Lines() ([]Line, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lines == nil || (len(b.lines.lines) == 0 && b.lines.dropped == 0) {
		return nil, 0
	}
	return append([]Line(nil), b.lines.lines...), b.lines.dropped
}

func (b *ErrorBag) buffer() *lineBuffer {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lines
}

// CaptureLine records a line on the request of the current goroutine, if that
// request captures lines. read is only called then; its values are serialized
// now, so later changes to them are not recorded.
func CaptureLine(read func() (level, message string, fields map[string]interface{}, ok bool)) {
	bag, found := CurrentBag()
	if !found {
		return
	}
	buffer := bag.buffer()
	if buffer == nil {
		return
	}
	level, message, values, ok := read()
	if !ok {
		return
	}
	if len(message) > maxMessageBytes {
		// ToValidUTF8 removes a character cut in half.
		message = strings.ToValidUTF8(message[:maxMessageBytes], "")
	}
	line := Line{Time: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Level: level, Message: message}
	if len(values) > 0 {
		line.Meta = buffer.clean(values)
	}
	data, err := json.Marshal(line)
	if err != nil {
		return
	}
	size := len(data) + 1 // and its comma

	bag.mu.Lock()
	defer bag.mu.Unlock()
	buffer.lines = append(buffer.lines, line)
	buffer.sizes = append(buffer.sizes, size)
	buffer.bytes += size
	for len(buffer.lines) > 0 && (len(buffer.lines) > buffer.maxLines || buffer.bytes+1 > buffer.maxBytes) {
		buffer.bytes -= buffer.sizes[0]
		buffer.lines, buffer.sizes = buffer.lines[1:], buffer.sizes[1:]
		buffer.dropped++
	}
}
