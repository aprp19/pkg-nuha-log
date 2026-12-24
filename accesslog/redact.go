package accesslog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
)

const redactedValue = "[REDACTED]"

// defaultSensitiveKeys are always redacted. Matching ignores case, "-" and "_",
// so "access_token", "accessToken" and "Access-Token" are the same key. See
// redact_words.go for the variants of these names that are redacted too.
var defaultSensitiveKeys = []string{
	"password", "new_password", "old_password", "current_password",
	"confirm_password", "password_confirmation",
	"token", "access_token", "refresh_token", "id_token", "document_token",
	"authorization", "proxy_authorization", "grpcgateway_authorization",
	"cookie", "set_cookie", "grpcgateway_cookie",
	"secret", "client_secret", "private_key",
	"api_key", "x_api_key", "x_ingest_key",
	"access_code", "otp", "pin",
}

// redactor decides which keys are hidden. It can only add to the defaults.
type redactor struct {
	keys  map[string]struct{}
	match func(key string) bool
}

var defaultRedactor = newRedactor(nil, nil)

func newRedactor(extra []string, match func(string) bool) *redactor {
	r := &redactor{keys: make(map[string]struct{}), match: match}
	for _, list := range [][]string{defaultSensitiveKeys, extra} {
		for _, key := range list {
			var buf [64]byte
			r.keys[string(appendNormalizedKey(buf[:0], key))] = struct{}{}
		}
	}
	return r
}

// appendNormalizedKey appends key in lower case without "-" and "_".
func appendNormalizedKey[T string | []byte](dst []byte, key T) []byte {
	for i := 0; i < len(key); i++ {
		switch c := key[i]; {
		case c == '_' || c == '-':
		case c >= 'A' && c <= 'Z':
			dst = append(dst, c+'a'-'A')
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

// Both matchers run for every key of every event, so they must not allocate.
func (r *redactor) isSensitive(key string) bool {
	var buf [64]byte
	normalized := appendNormalizedKey(buf[:0], key)
	if _, ok := r.keys[string(normalized)]; ok || hasSensitivePart(normalized) || hasSensitiveWord(key) {
		return true
	}
	return r.match != nil && r.match(key)
}

func (r *redactor) isSensitiveBytes(key []byte) bool {
	var buf [64]byte
	normalized := appendNormalizedKey(buf[:0], key)
	if _, ok := r.keys[string(normalized)]; ok || hasSensitivePart(normalized) || hasSensitiveWord(key) {
		return true
	}
	return r.match != nil && r.match(string(key))
}

// value returns a redacted copy. Structs, typed maps and other composite values
// are converted through JSON so their fields are checked too.
func (r *redactor) value(value interface{}) interface{} {
	switch v := value.(type) {
	case nil, bool, string, []string, json.Number,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return v
	case json.RawMessage:
		return json.RawMessage(r.json(v))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "[UNSERIALIZABLE]"
		}
		return v
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = r.value(item)
		}
		return out
	case map[string]interface{}:
		return r.object(v)
	case []byte:
		return fmt.Sprintf("<%d bytes>", len(v))
	default:
		data, err := jsonMarshal(v)
		if err != nil {
			return "[UNSERIALIZABLE]"
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		var parsed interface{}
		if err := decoder.Decode(&parsed); err != nil {
			return "[UNSERIALIZABLE]"
		}
		return r.value(parsed)
	}
}

func (r *redactor) object(obj map[string]interface{}) map[string]interface{} {
	if obj == nil {
		return nil
	}
	result := make(map[string]interface{}, len(obj))
	for key, value := range obj {
		if r.isSensitive(key) {
			result[key] = redactedValue
			continue
		}
		result[key] = r.value(value)
	}
	return result
}

func isSensitiveKey(key string) bool {
	return defaultRedactor.isSensitive(key)
}

func sanitizeValue(value interface{}) interface{} {
	return defaultRedactor.value(value)
}

func sanitizeObject(obj map[string]interface{}) map[string]interface{} {
	return defaultRedactor.object(obj)
}

// payload wraps a captured body without decoding it. It does not redact:
// finalize does that once for the whole event, before any size limit is applied.
func payload(body []byte) interface{} {
	if len(body) == 0 {
		return nil
	}
	if json.Valid(body) {
		return json.RawMessage(body)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		// Looks like JSON but is not, so it cannot be redacted.
		return omittedBody("unparseable JSON")
	}
	return string(body)
}

func omittedBody(reason string) map[string]interface{} {
	return map[string]interface{}{"_truncated": true, "_omitted": reason}
}
