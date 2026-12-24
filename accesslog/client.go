package accesslog

import (
	"context"
	"fmt"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/aprp19/pkg-nuha-log/internal/activityctx"
	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog/log"
)

// ActorExtractor reads actor fields from a context (optional override per service).
type ActorExtractor func(ctx context.Context) Actor

// HTTPActorExtractor reads actor fields from an Echo request.
type HTTPActorExtractor func(c echo.Context) Actor

// ClientConfig configures an activity log client. Only ServiceName and a
// destination (IngestionURL or Sender) are needed; zero values use defaults.
type ClientConfig struct {
	IngestionURL string
	ServiceName  string
	IngestAPIKey string
	// MaxResponseBytes limits the logged response body (default 64 KiB).
	MaxResponseBytes int
	// HTTPClient is used by the default Sender.
	HTTPClient *http.Client

	// Source identifies this installation on every event.
	Source Source

	// SkipMethods replaces the default gRPC skip list (health and reflection).
	SkipMethods func(fullMethod string) bool
	// Skip excludes HTTP or gRPC requests from logging. Use it for sampling too.
	Skip func(info RequestInfo) bool

	// Deprecated: ignored. Use DisableRequestCode.
	RequestCodeField bool
	// DisableRequestCode stops recording request_code on unary gRPC events.
	DisableRequestCode bool

	// ActorExtractor replaces the default gRPC actor extraction. On HTTP, its
	// non-empty fields take priority over the defaults.
	ActorExtractor ActorExtractor
	// HTTPActorExtractor replaces the default HTTP actor extraction.
	HTTPActorExtractor HTTPActorExtractor
	// Actor adjusts the default actor extraction, including JWT handling.
	Actor ActorConfig
	// TenantResolver sets actor.tenant_hub_id for a request. An empty result
	// keeps the value taken from headers, claims or an extractor.
	TenantResolver func(info RequestInfo) string
	// AttributeResolver adds Actor.Attributes for a request, for values that only
	// code can derive. Its entries replace the same names found by ActorConfig.
	AttributeResolver func(info RequestInfo) map[string]string

	// Logs records the lines logged during each request. Off by default.
	Logs LogsConfig

	// RedactKeys are redacted in addition to the built-in keys.
	RedactKeys []string
	// RedactMatch redacts any further key for which it returns true.
	RedactMatch func(key string) bool
	// Capture controls which payloads are recorded and their size.
	Capture CaptureConfig

	// RequestIDHeaders may carry a correlation ID (default "X-Request-Id").
	RequestIDHeaders []string

	// Disabled turns off event capture. Trace propagation keeps working.
	Disabled bool

	// Sender replaces the default HTTP delivery.
	Sender Sender
	// IngestPath defaults to /api/logs.
	IngestPath string
	// IngestKeyHeader defaults to X-Ingest-Key.
	IngestKeyHeader string
	// Headers are added to every ingestion request.
	Headers map[string]string
	// QueueSize (default 1000) and Workers (default 4) bound delivery.
	QueueSize int
	Workers   int
	// SendTimeout bounds one delivery attempt (default 5s).
	SendTimeout time.Duration
	// MaxRetries is the number of retries after a failed attempt (default 3).
	// A negative value disables retries.
	MaxRetries int
	// RetryBackoff is the first retry delay (default 500ms). It doubles up to 30s.
	RetryBackoff time.Duration
	// OnError receives delivery failures and dropped events. By default they are
	// logged with zerolog. It must be safe for concurrent use and not block.
	OnError func(err error, event AccessLogEvent)
}

// Client captures activity logs and delivers them in the background.
type Client struct {
	logs             LogsConfig
	serviceName      string
	maxResponseBytes int
	skipMethods      func(fullMethod string) bool
	skip             func(RequestInfo) bool
	requestCodeField bool
	actorExtractor   ActorExtractor
	httpExtractor    HTTPActorExtractor
	actors           actorResolver
	tenantResolver   func(RequestInfo) string
	attrResolver     func(RequestInfo) map[string]string
	source           *Source
	redact           *redactor
	capture          CaptureConfig
	disabled         bool
	requestIDHeaders []string
	dispatcher       *dispatcher
	warnNoTarget     sync.Once
}

// NewClient creates an activity log client for producer services.
func NewClient(cfg ClientConfig) *Client {
	maxBytes := cfg.MaxResponseBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxBodyBytes
	}

	capture := cfg.Capture
	if capture.MaxRequestBytes <= 0 {
		capture.MaxRequestBytes = maxBytes
	}
	if capture.MaxCaptureBytes <= 0 {
		capture.MaxCaptureBytes = defaultMaxCaptureBytes
	}
	capture.MaxCaptureBytes = max(capture.MaxCaptureBytes, capture.MaxRequestBytes, maxBytes)

	skipFn := cfg.SkipMethods
	if skipFn == nil {
		skipFn = defaultSkipMethods
	}

	sender := cfg.Sender
	if sender == nil && cfg.IngestionURL != "" {
		sender = &HTTPSender{
			URL:          ingestEndpoint(cfg.IngestionURL, cfg.IngestPath),
			APIKey:       cfg.IngestAPIKey,
			APIKeyHeader: cfg.IngestKeyHeader,
			Headers:      cfg.Headers,
			Client:       cfg.HTTPClient,
		}
	}

	c := &Client{
		serviceName:      cfg.ServiceName,
		maxResponseBytes: maxBytes,
		skipMethods:      skipFn,
		skip:             cfg.Skip,
		requestCodeField: !cfg.DisableRequestCode,
		actorExtractor:   cfg.ActorExtractor,
		httpExtractor:    cfg.HTTPActorExtractor,
		actors:           newActorResolver(cfg.Actor),
		tenantResolver:   cfg.TenantResolver,
		attrResolver:     cfg.AttributeResolver,
		source:           resolveSource(cfg.Source),
		logs:             cfg.Logs,
		redact:           newRedactor(cfg.RedactKeys, cfg.RedactMatch),
		capture:          capture,
		disabled:         cfg.Disabled,
		requestIDHeaders: orDefault(cfg.RequestIDHeaders, "X-Request-Id"),
	}
	if sender != nil {
		c.dispatcher = newDispatcher(sender, dispatcherConfig{
			queueSize:    cfg.QueueSize,
			workers:      cfg.Workers,
			timeout:      cfg.SendTimeout,
			maxRetries:   cfg.MaxRetries,
			retryBackoff: cfg.RetryBackoff,
			onError:      cfg.OnError,
		})
	}
	return c
}

// Shutdown stops accepting events and waits for queued events to be sent, or for
// ctx to end. Call it after the HTTP and gRPC servers have stopped.
func (c *Client) Shutdown(ctx context.Context) error {
	if c.dispatcher == nil {
		return nil
	}
	return c.dispatcher.shutdown(ctx)
}

func defaultSkipMethods(fullMethod string) bool {
	switch fullMethod {
	case "/grpc.health.v1.Health/Check",
		"/grpc.reflection.v1.ServerReflection/ServerReflectionInfo",
		"/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo":
		return true
	default:
		return false
	}
}

func (c *Client) shouldSkipGRPC(ctx context.Context, fullMethod string) bool {
	if c.skipMethods != nil && c.skipMethods(fullMethod) {
		return true
	}
	return c.skip != nil && c.skip(grpcRequestInfo(ctx, fullMethod, nil))
}

// publish completes an event and queues it for delivery.
func (c *Client) publish(event AccessLogEvent, info func() RequestInfo) {
	if c.tenantResolver != nil {
		if tenant := c.tenantResolver(info()); tenant != "" {
			event.Actor.TenantHubID = strPtr(tenant)
		}
	}
	if c.attrResolver != nil {
		for name, value := range c.attrResolver(info()) {
			if value != "" {
				event.Actor.setAttribute(name, value)
			}
		}
	}
	event.Source = c.source
	c.finalize(&event)

	if c.dispatcher == nil {
		c.warnNoTarget.Do(func() {
			log.Warn().Msg("activity log ingestion URL not configured; events are discarded")
		})
		return
	}
	c.dispatcher.enqueue(event)
}

// GroupWrapper returns a function that wraps handlers with a fixed module tag.
func (c *Client) GroupWrapper(module string) func(echo.HandlerFunc) echo.HandlerFunc {
	return func(h echo.HandlerFunc) echo.HandlerFunc {
		return c.Wrap(module, h)
	}
}

// Wrap wraps a single Echo handler with activity log capture and async send.
// A panicking handler is logged with status 500 and the panic is re-raised.
func (c *Client) Wrap(module string, h echo.HandlerFunc) echo.HandlerFunc {
	name := handlerName(h)
	return func(ctx echo.Context) error {
		if c.skip != nil && c.skip(echoRequestInfo(ctx)) {
			return h(ctx)
		}

		start := time.Now()
		reqCtx := activityctx.WithErrorBag(ctx.Request().Context())
		reqCtx = attachTraceContext(reqCtx, ctx.Request().Header.Get(traceparentHeader))
		ctx.SetRequest(ctx.Request().WithContext(reqCtx))
		defer activityctx.Enter(reqCtx)()

		if c.disabled {
			return h(ctx)
		}
		c.captureLines(reqCtx)

		cacheRequestBodyLimit(ctx, c.capture.MaxCaptureBytes)
		buf := newResponseBuffer(ctx.Response().Writer, c.capture.MaxCaptureBytes)
		ctx.Response().Writer = buf

		record := func(handlerErr error, statusCode int, stack []byte) {
			var responseBody interface{}
			if !c.capture.DisableResponseBody {
				responseBody = buf.Body()
			}

			event := AccessLogEvent{
				Service:       c.serviceName,
				Module:        module,
				Handler:       httpHandlerName(name, ctx),
				Method:        ctx.Request().Method,
				Path:          ctx.Request().URL.Path,
				Route:         ctx.Path(),
				Transport:     TransportHTTP,
				StatusCode:    statusCode,
				RequestParams: buildRequestParams(ctx),
				ResponseBody:  responseBodyIfSuccess(handlerErr, statusCode, responseBody),
				Error:         buildError(ctx, handlerErr, responseBody, statusCode),
				Timestamp:     eventTimestamp(),
				RequestID:     c.httpRequestID(ctx),
				RequestBytes:  httpRequestBytes(ctx),
				ResponseBytes: buf.written,
			}
			if c.capture.ClientInfo {
				event.Client = &ClientInfo{IP: ctx.RealIP(), UserAgent: ctx.Request().UserAgent()}
			}
			describeError(event.Error, handlerErr, stack)
			c.addLines(&event, reqCtx)
			setDurationFromStart(&event, start)

			event.Actor = c.captureHTTPActor(ctx)
			applyTraceFields(&event, traceFieldsFromContext(reqCtx))

			c.publish(event, func() RequestInfo { return echoRequestInfo(ctx) })
		}

		completed := false
		defer func() {
			if completed {
				return
			}
			if r := recover(); r != nil {
				record(fmt.Errorf("panic: %v", r), http.StatusInternalServerError, debug.Stack())
				panic(r)
			}
		}()

		handlerErr := h(ctx)
		completed = true

		record(handlerErr, statusCodeFromContext(ctx, handlerErr), nil)
		return handlerErr
	}
}
