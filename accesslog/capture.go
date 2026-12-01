package accesslog

import "encoding/json"

const (
	defaultMaxBodyBytes    = 64 << 10
	defaultMaxCaptureBytes = 1 << 20

	reasonOverCaptureLimit = "body exceeds capture limit"
)

// CaptureConfig controls what is recorded. The zero value records everything.
type CaptureConfig struct {
	// DisableRequestBody leaves request bodies out of events.
	DisableRequestBody bool
	// DisableResponseBody leaves out response_body and error.response.
	DisableResponseBody bool
	// DisableMetadata leaves gRPC metadata out of events.
	DisableMetadata bool
	// ClientInfo records the caller's IP address and user agent.
	ClientInfo bool
	// MaxRequestBytes limits the logged request body. Defaults to MaxResponseBytes.
	MaxRequestBytes int
	// MaxCaptureBytes is the largest HTTP body held in memory for redaction
	// (default 1 MiB, never below the logging limits). Larger bodies are omitted.
	MaxCaptureBytes int
}

// finalize applies redaction, capture switches and size limits to an event.
// Every event passes through here before it is queued.
func (c *Client) finalize(event *AccessLogEvent) {
	if params := event.RequestParams; params != nil {
		if c.capture.DisableRequestBody {
			delete(params, "body")
		}
		if c.capture.DisableMetadata {
			delete(params, "metadata")
		}
		params = c.redact.object(params)
		if body, ok := params["body"]; ok {
			params["body"] = limitValue(body, c.capture.MaxRequestBytes)
		}
		event.RequestParams = params
	}

	if !c.capture.ClientInfo {
		event.Client = nil
	}
	if c.capture.DisableResponseBody {
		event.ResponseBody = nil
	}
	if event.ResponseBody != nil {
		event.ResponseBody = limitValue(c.redact.value(event.ResponseBody), c.maxResponseBytes)
	}

	if event.Error == nil {
		return
	}
	failure := *event.Error
	if c.capture.DisableResponseBody {
		failure.Response = nil
	}
	if failure.Response != nil {
		failure.Response = limitValue(c.redact.value(failure.Response), c.maxResponseBytes)
	}
	if failure.Context != nil {
		redacted := c.redact.object(failure.Context)
		if limited, ok := limitValue(redacted, c.maxResponseBytes).(map[string]interface{}); ok {
			failure.Context = limited
		}
	}
	event.Error = &failure
}

// limitValue replaces a value whose encoded form exceeds maxBytes with a
// truncated preview. The value must already be redacted.
func limitValue(value interface{}, maxBytes int) interface{} {
	if value == nil || maxBytes <= 0 {
		return value
	}

	if budget := maxBytes; fitsWithin(value, &budget) {
		return value
	}

	var data []byte
	switch v := value.(type) {
	case string:
		data = []byte(v)
	case json.RawMessage:
		data = v
	default:
		encoded, err := jsonMarshal(value)
		if err != nil {
			return "[UNSERIALIZABLE]"
		}
		data = encoded
	}

	if len(data) <= maxBytes {
		return value
	}
	return map[string]interface{}{
		"_truncated": true,
		"_raw":       string(data[:maxBytes]),
	}
}

// fitsWithin reports that value certainly encodes to at most *budget bytes. It
// uses worst-case sizes, so false only means the value must be measured.
func fitsWithin(value interface{}, budget *int) bool {
	switch v := value.(type) {
	case json.RawMessage:
		*budget -= len(v)
	case nil, bool:
		*budget -= 5
	case float64, int, int64:
		*budget -= 24
	case string:
		*budget -= 6*len(v) + 2
	case []interface{}:
		*budget -= 2
		for _, item := range v {
			*budget--
			if *budget < 0 || !fitsWithin(item, budget) {
				return false
			}
		}
	case map[string]interface{}:
		*budget -= 2
		for key, item := range v {
			*budget -= 6*len(key) + 4
			if *budget < 0 || !fitsWithin(item, budget) {
				return false
			}
		}
	default:
		return false
	}
	return *budget >= 0
}
