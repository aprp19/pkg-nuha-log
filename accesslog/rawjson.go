package accesslog

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
)

// rewriter replaces values inside a JSON document without decoding it. The input
// must be valid JSON. It copies only when something has to change.
type rewriter struct {
	data []byte
	pos  int
	out  []byte // nil until the first replacement
	done int    // bytes of data already copied to out
	// replace returns the new value for a member, or nil to keep it.
	replace func(key, value []byte) []byte
}

func rewriteJSON(data []byte, replace func(key, value []byte) []byte) []byte {
	w := rewriter{data: data, replace: replace}
	w.value()
	if w.out == nil {
		return data
	}
	return append(w.out, data[w.done:]...)
}

// json hides the values of sensitive keys at any depth.
func (r *redactor) json(data []byte) []byte {
	return rewriteJSON(data, func(key, _ []byte) []byte {
		if r.isSensitiveBytes(key) {
			return quotedRedacted
		}
		return nil
	})
}

var quotedRedacted = []byte(`"` + redactedValue + `"`)

// summarizeBinary replaces base64 file contents with their decoded size.
func summarizeBinary(data []byte) []byte {
	return rewriteJSON(data, func(key, value []byte) []byte {
		if len(value) == 0 || value[0] != '"' || !isBinaryKey(string(key)) {
			return nil
		}
		// value runs to the end of the document, so find where the string stops.
		w := rewriter{data: value}
		w.text()
		return []byte(`"<` + strconv.Itoa(base64Length(string(value[1:w.pos-1]))) + ` bytes>"`)
	})
}

func isBinaryKey(key string) bool {
	return key == "chunk" || strings.HasSuffix(key, "_content")
}

// base64Length returns the decoded size of a base64 string, which is how
// protojson writes bytes fields.
func base64Length(s string) int {
	return base64.StdEncoding.DecodedLen(len(s)) - (len(s) - len(strings.TrimRight(s, "=")))
}

func (w *rewriter) space() {
	for w.pos < len(w.data) {
		switch w.data[w.pos] {
		case ' ', '\t', '\r', '\n', ',', ':':
			w.pos++
		default:
			return
		}
	}
}

// text consumes a string, including its quotes.
func (w *rewriter) text() {
	for w.pos++; w.pos < len(w.data); w.pos++ {
		switch w.data[w.pos] {
		case '\\':
			w.pos++
		case '"':
			w.pos++
			return
		}
	}
}

// value consumes one value, applying replacements to object members inside it.
func (w *rewriter) value() {
	w.space()
	if w.pos >= len(w.data) {
		return
	}
	switch w.data[w.pos] {
	case '{':
		w.pos++
		for {
			w.space()
			if w.pos >= len(w.data) || w.data[w.pos] == '}' {
				w.pos++
				return
			}
			w.member()
		}
	case '[':
		w.pos++
		for {
			w.space()
			if w.pos >= len(w.data) || w.data[w.pos] == ']' {
				w.pos++
				return
			}
			w.value()
		}
	case '"':
		w.text()
	default:
		for w.pos < len(w.data) {
			switch w.data[w.pos] {
			case ' ', '\t', '\r', '\n', ',', '}', ']':
				return
			}
			w.pos++
		}
	}
}

func (w *rewriter) member() {
	start := w.pos
	w.text()
	key := w.data[start+1 : w.pos-1]
	if bytes.IndexByte(key, '\\') >= 0 {
		// An escaped key such as "password" must still match.
		var decoded string
		if json.Unmarshal(w.data[start:w.pos], &decoded) == nil {
			key = []byte(decoded)
		}
	}

	w.space()
	valueStart := w.pos
	// A container is only measured if a replacement needs its extent, so each
	// byte is scanned a constant number of times whatever the nesting depth.
	replacement := w.replace(key, w.data[valueStart:])
	if replacement == nil {
		w.value()
		return
	}
	w.skip()
	if w.out == nil {
		w.out = make([]byte, 0, len(w.data))
	}
	w.out = append(append(w.out, w.data[w.done:valueStart]...), replacement...)
	w.done = w.pos
}

// skip consumes one value without looking inside it.
func (w *rewriter) skip() {
	depth := 0
	for w.pos < len(w.data) {
		switch w.data[w.pos] {
		case '{', '[':
			depth++
			w.pos++
		case '}', ']':
			depth--
			w.pos++
		case '"':
			w.text()
		case ' ', '\t', '\r', '\n', ',', ':':
			w.pos++
			continue
		default:
			w.value() // a number, true, false or null
		}
		if depth <= 0 {
			return
		}
	}
}
