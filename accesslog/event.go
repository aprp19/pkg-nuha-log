package accesslog

const (
	TransportHTTP = "http"
	TransportGRPC = "grpc"
)

// Actor holds user/context metadata for an activity log event.
type Actor struct {
	UserID       *int    `json:"user_id,omitempty"`
	UserEmail    *string `json:"user_email,omitempty"`
	UserUUID     *string `json:"user_uuid,omitempty"`
	UserName     *string `json:"user_name,omitempty"`
	CodeHospital *string `json:"code_hospital,omitempty"`
	ClientKey    *string `json:"client_key,omitempty"`
	TenantHubID  *string `json:"tenant_hub_id,omitempty"`
	// Attributes carries application-specific actor facts (employee number, role,
	// company, ...). Names and sources are set with ActorConfig.Attributes, so a
	// new application needs no change to this package.
	Attributes map[string]string `json:"attributes,omitempty"`
}

// AccessLogError holds structured failure details for an activity log event.
type AccessLogError struct {
	// Type is the Go type of the root cause, or "panic".
	Type string `json:"type,omitempty"`
	// Stack is the goroutine stack of a panic.
	Stack    string                 `json:"stack,omitempty"`
	Message  string                 `json:"message,omitempty"`
	Cause    string                 `json:"cause,omitempty"`
	Context  map[string]interface{} `json:"context,omitempty"`
	Response interface{}            `json:"response,omitempty"`
}

// ClientInfo describes the caller. It is personal data and is recorded only when
// CaptureConfig.ClientInfo is set.
type ClientInfo struct {
	IP        string `json:"ip,omitempty" bson:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty" bson:"user_agent,omitempty"`
}

// AccessLogEvent is the wire format sent by producers. This package only captures
// and transports it; reading, deriving and validating belong to the services that
// receive it. Bodies are carried as raw JSON.
type AccessLogEvent struct {
	Service       string                 `json:"service"`
	Module        string                 `json:"module"`
	Handler       string                 `json:"handler,omitempty"`
	Method        string                 `json:"method"`
	Path          string                 `json:"path"`
	Route         string                 `json:"route,omitempty"`
	Transport     string                 `json:"transport,omitempty"`
	RequestCode   string                 `json:"request_code,omitempty"`
	StatusCode    int                    `json:"status_code"`
	DurationMs    *int64                 `json:"duration_ms,omitempty"`
	DurationUs    *int64                 `json:"duration_us,omitempty"`
	RequestParams map[string]interface{} `json:"request_params,omitempty"`
	ResponseBody  interface{}            `json:"response_body,omitempty"`
	Actor         Actor                  `json:"actor,omitzero"`
	Error         *AccessLogError        `json:"error,omitempty"`
	TraceID       string                 `json:"trace_id,omitempty" bson:"trace_id,omitempty"`
	SpanID        string                 `json:"span_id,omitempty" bson:"span_id,omitempty"`
	ParentSpanID  string                 `json:"parent_span_id,omitempty" bson:"parent_span_id,omitempty"`
	Source        *Source                `json:"source,omitempty" bson:"source,omitempty"`
	// RequestID is the correlation ID sent by the caller or set on the response.
	RequestID string      `json:"request_id,omitempty" bson:"request_id,omitempty"`
	Client    *ClientInfo `json:"client,omitempty" bson:"client,omitempty"`
	// RequestBytes and ResponseBytes are payload sizes; zero is omitted.
	RequestBytes  int64  `json:"request_bytes,omitempty" bson:"request_bytes,omitempty"`
	ResponseBytes int64  `json:"response_bytes,omitempty" bson:"response_bytes,omitempty"`
	GRPCCode      string `json:"grpc_code,omitempty" bson:"grpc_code,omitempty"`
	Timestamp     string `json:"timestamp"`
	// Logs are the lines written during the request, when ClientConfig.Logs is on.
	Logs        []LogLine `json:"logs,omitempty"`
	LogsDropped int       `json:"logs_dropped,omitempty"`
}
