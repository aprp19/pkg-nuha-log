# accesslog — Activity logging client

> Module root: [../README.md](../README.md) · AI integration: [../AGENTS.md](../AGENTS.md)

Client library that captures controller-level **activity logs** and sends them to **hub-ingestion-service**. It only captures, redacts and transports; **hub-logs-service** reads, derives and validates. Supports **HTTP (Echo)** and **gRPC (unary + streaming)**.

## Installation

```bash
go get github.com/aprp19/pkg-nuha-log@v0.5.0
```

```go
import "github.com/aprp19/pkg-nuha-log/accesslog"
```

## How it works

```
Your Echo handler
      │
      ▼
 accesslog.Wrap / GroupWrapper
      │  captures request + response
      ▼
 POST hub-ingestion-service/api/logs  (async, fire-and-forget)
      │
      ▼
 Redpanda → consumer-service
```

Logging never blocks your HTTP response. Failed sends are retried, then reported. Requires Go 1.25+.

## Configuration

Add to your service `.env`:

```env
HUB_INGESTION_URL=http://hub-ingestion-service:8080
INGEST_API_KEY=your-shared-secret          # optional, must match hub-ingestion-service
ACCESS_LOG_MAX_RESPONSE_BYTES=65536        # optional, default 64KB
```

These names are a convention used by hub services.

| Variable | Required | Description |
|----------|----------|-------------|
| `HUB_INGESTION_URL` | yes | Base URL of hub-ingestion-service |
| `INGEST_API_KEY` | no | Sent as `X-Ingest-Key` header |
| `ACCESS_LOG_MAX_RESPONSE_BYTES` | no | Max response body captured (default `65536`) |

## Configuration options

Only `ServiceName` and a destination (`IngestionURL` or `Sender`) are needed. Zero values use the defaults. The library reads no environment variables; each application passes values in.

| Field | Default | Purpose |
|-------|---------|---------|
| `Source` | none | Identifies this installation on every event |
| `Disabled` | `false` | Turns off capture; trace propagation keeps working |
| `Skip` | none | Excludes HTTP or gRPC requests; use it for sampling |
| `SkipMethods` | health, reflection | Replaces the gRPC skip list |
| `DisableRequestCode` | `false` | Stops recording `request_code` |
| `MaxResponseBytes` | 64 KiB | Largest logged response body |
| `Capture` | all but client info | Switches for bodies, metadata and client info; size limits |
| `RequestIDHeaders` | `X-Request-Id` | Headers or metadata holding a request ID |
| `Logs` | off | Record log lines on each request, see [Log lines](#log-lines-on-each-request) |
| `RedactKeys`, `RedactMatch` | none | Redact more keys (built-in keys cannot be removed) |
| `Actor` | nuha-auth rules | Token, claim, cookie, header and context key names |
| `ActorExtractor`, `HTTPActorExtractor` | none | Custom actor extraction |
| `TenantResolver` | none | Sets `actor.tenant_hub_id` per request |
| `Sender` | HTTP | Custom delivery |
| `IngestPath`, `IngestKeyHeader`, `Headers`, `HTTPClient` | `/api/logs`, `X-Ingest-Key` | HTTP delivery settings |
| `QueueSize`, `Workers` | 1000, 4 | Bound delivery |
| `SendTimeout` | 5s | Per attempt |
| `MaxRetries`, `RetryBackoff` | 3, 500ms | Retries with doubling delay; negative disables |
| `OnError` | zerolog | Receives failures and dropped events |

## Event detail and performance

| Field | Content |
|-------|---------|
| `request_id` | From `X-Request-Id` (change with `RequestIDHeaders`) |
| `request_bytes`, `response_bytes` | Payload sizes; for gRPC, protobuf sizes |
| `grpc_code` | gRPC status name, such as `NotFound` |
| `error.type` | Go type of the root cause, or `panic` |
| `error.stack` | Stack of a panic (up to 8 KiB) |
| `client.ip`, `client.user_agent` | Only with `Capture.ClientInfo`; this is personal data |
| `request_params.stream` | `messages_received`, `messages_sent`, and chunk totals for uploads |

`client.ip` on HTTP follows your Echo `IPExtractor`; configure it, or callers can supply their own address. On gRPC it is the connected peer, which may be a proxy.

For streaming RPCs, `response_body` is the **first** message sent. Messages over `Capture.MaxCaptureBytes` are omitted.

### Efficiency

Bodies are never decoded. They are checked, redacted in place on the raw bytes, and sent as they are. Measure with `go test ./accesslog -run '^$' -bench .`

## Log lines on each request

Shows what was logged while a request was handled, in the log hub's **Logs** tab. Two steps, at startup:

```go
log.Logger = log.Output(logger.CaptureLines(zerolog.ConsoleWriter{Out: os.Stderr})) // pkg-nuha-log/logger

accesslog.ClientConfig{Logs: accesslog.LogsConfig{Enabled: true}}
```

Every zerolog call that reaches that writer is recorded, including `log.Info()` and `logger.Error()`, at the logger's own level. Output is unchanged. Not recorded: a logger built with its own writer, lines from goroutines the handler starts, and lines outside a request.

**Messages are not redacted, and neither is a secret inside a text field under another key, such as an error string that holds a URL.** Check log calls for passwords and one-time codes before turning this on. Fields are redacted by key name, and query strings are cut from `url`, `baseURL`, `path` and `originalUrl`.

A request keeps at most 100 lines and 32 KiB (`MaxLines`, `MaxBytes`); the oldest are dropped first and counted. A message and a line's fields are each cut at 4 KiB. The log hub needs hub-logs-service and hub-consumer-service versions that store log lines; older ones discard them.

## Source: SaaS and on-premise

`service` names the application. `source` says which installation of it sent the event.

```go
Source: accesslog.Source{
    Environment: "production",
    Deployment:  accesslog.DeploymentOnPremise, // or DeploymentSaaS
    InstanceID:  "site-001",
    Region:      "id-jkt",
    Version:     "1.4.0",
    Attributes:  map[string]string{"customer": "rs-example"},
},
```

All fields are optional. `Host` defaults to the machine host name. With no `Source`, the field is omitted. The tenant of a single request is recorded in `actor` (`tenant_hub_id`, `code_hospital`, `client_key`).

Storing `source` needs the updated services; see [../docs/UPGRADE-v0.4.0.md](../docs/UPGRADE-v0.4.0.md).

## Authentication differences between applications

```go
Actor: accesslog.ActorConfig{
    Priority:     accesslog.ActorPriorityContext, // trust auth middleware first
    TokenHeaders: []string{"Authorization", "X-Auth-Token"},
    CookieNames:  []string{"my_session"},
    UserIDClaims: []string{"uid"},
    UUIDClaims:   []string{"sub"},       // non-numeric user IDs
    TenantClaims: []string{"tenant_id"},
    ContextKeys:  accesslog.ContextKeys{UserID: "accountID"},
},
```

| Need | Setting |
|------|---------|
| Verify signatures, or read a non-JWT token | `ClaimsParser` |
| Ignore tokens completely | `DisableJWT: true` |
| Turn off one lookup, such as cookies | An empty, non-nil list: `CookieNames: []string{}` |
| Take full control | `HTTPActorExtractor`, `ActorExtractor` |

The default priority is `ActorPriorityJWT`. The default parser does **not** verify the token, so on public routes or with cookie or API-key authentication a forged token can set the logged user. Use `ActorPriorityContext` or a verifying `ClaimsParser` there.

## Delivery and shutdown

Events are queued and sent in the background, so requests are never blocked. Network errors and status 408, 429 and 5xx are retried. A full queue drops new events and reports `ErrQueueFull`. A retried event can be delivered twice.

Call `Shutdown` after your servers have stopped:

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
err := logClient.Shutdown(ctx)
```

The queue is in memory. For long outages, implement `Sender` with durable storage. Return `accesslog.Permanent(err)` from a `Sender` to stop retries.

## Quick start

### 1. Initialize once at startup

```go
package main

import (
    "os"
    "github.com/aprp19/pkg-nuha-log/accesslog"
)

var accessLog *accesslog.Client

func initAccessLog() {
    accessLog = accesslog.NewClient(accesslog.ClientConfig{
        IngestionURL:     os.Getenv("HUB_INGESTION_URL"),
        ServiceName:      "hub-user-service",   // your service name
        IngestAPIKey:     os.Getenv("INGEST_API_KEY"),
        MaxResponseBytes: 65536,
    })
}
```

### 2. Wrap routes at controller/module level

Use `GroupWrapper` once per controller — same idea as `@OpenApiAccessLog('user')`:

```go
package routes

import (
    "your-service/internal/app/user/controller"
    "github.com/aprp19/pkg-nuha-log/accesslog"
    "github.com/labstack/echo/v4"
)

func RegisterRoutes(api *echo.Group, ctrl *controller.Controller, logClient *accesslog.Client) {
    wrap := logClient.GroupWrapper("user")

    users := api.Group("/users")
    users.GET("/:id", wrap(ctrl.GetByID))
    users.POST("", wrap(ctrl.Create))
    users.PUT("/:id", wrap(ctrl.Put))
    users.DELETE("/:id", wrap(ctrl.Delete))
}
```

### 3. Single handler (optional)

```go
api.GET("/profile", accessLog.Wrap("user", ctrl.GetProfile))
```

No changes needed inside your controller — wrap at the route registration layer.

## gRPC integration

See **[AGENTS.md](../AGENTS.md)** for the full AI integration playbook. Summary:

### 1. Register interceptors at gRPC server bootstrap

Auth outer, activity log inner (matches crm-gateway / crm-organization):

```go
grpcServer := grpc.NewServer(
    grpc.ChainUnaryInterceptor(
        middleware.GRPCAuthInterceptor(cfg),
        logClient.UnaryServerInterceptor("organization"),
    ),
    grpc.ChainStreamInterceptor(
        logClient.StreamServerInterceptor("organization"),
    ),
)
```

### 2. What gRPC events look like

| Field | Value |
|-------|-------|
| `method` | `"gRPC"` |
| `transport` | `"grpc"` |
| `path` / `route` | Full method e.g. `/organization.OrganizationService/ConnectOrganizationCrm` |
| `handler` | Short method name, or `Method/REQUEST_CODE` when proto has `GetRequestCode()` |
| `request_code` | e.g. `CREATE_ORGANIZATION` (organization-style dispatch) |
| `status_code` | HTTP-like code mapped from gRPC status |
| `request_params` | `{ "body": <protojson>, "metadata": {...} }` |

### 3. Streaming RPCs

For client-streaming uploads (e.g. `UploadFile`):

- First message metadata is captured (filename, content_type, size)
- Chunk count and total bytes are logged
- Raw chunk bytes are **not** logged
- `stream.Context()` carries the trace and error capture context

### 4. Skipped methods (default)

- `/grpc.health.v1.Health/Check`
- `/grpc.reflection.v1.ServerReflection/ServerReflectionInfo`
- `/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo`

Override with `ClientConfig.SkipMethods`.

## What gets captured

| Field | Source |
|-------|--------|
| `service` | `ClientConfig.ServiceName` |
| `module` | First arg to `GroupWrapper` / `Wrap` |
| `handler` | Go method name (e.g. `GetByID`) |
| `method` | HTTP method |
| `path` | Request URL path |
| `route` | Echo route template (e.g. `/api/users/:id`) |
| `transport` | `"http"` or `"grpc"` |
| `request_code` | gRPC dispatch code when present |
| `status_code` | Response status |
| `duration_us` | Handler wall-clock time when under 1ms (microseconds) |
| `duration_ms` | Handler wall-clock time when 1ms or longer (milliseconds) |
| `request_params` | Sanitized query string, path params, and body |
| `response_body` | Redacted response on **success** (max 64KB) |
| `actor` | Identity from the token and auth middleware |
| `error` | Structured failure details on **error** responses (see below) |
| `trace_id` | W3C trace ID (32 hex chars); shared across hops in a distributed trace (v0.3.0+) |
| `span_id` | Span ID for this hop (16 hex chars) (v0.3.0+) |
| `parent_span_id` | Parent span ID from inbound `traceparent` (empty on trace root) (v0.3.0+) |
| `source` | `ClientConfig.Source` (v0.4.0+) |
| `timestamp` | RFC 3339 UTC with milliseconds |

### Error object (`error`)

On failed requests (`status_code >= 400` or handler returned an error), the event includes a nested `error` object instead of top-level `response_body`:

| Field | Source |
|-------|--------|
| `message` | Auto-captured from `logger.Error().Msg()` (v0.2.1+) or explicit `SetErrorMessage` / `LogError` |
| `cause` | Underlying returned error (`err.Error()` or gRPC status message) |
| `context` | Auto-captured from `logger.Error().Str()` fields (v0.2.1+) or explicit `SetErrorContext` / `LogError` |
| `response` | JSON error payload sent to the client (buffered body, `SetErrorResponse`, or `echo.HTTPError` map message) |

Import **`github.com/aprp19/pkg-nuha-log/logger`** (not raw `zerolog`) so Error logs inside a request are auto-captured by the accesslog interceptor/wrapper. Hub producers typically delegate via `pkg/logger.Error = nuhalog.Error`.

**5xx-only policy:** use `logger.Error` for server-side failures (HTTP status `>= 500`, gRPC `codes.Internal` / `Unknown`). Avoid `logger.Error` on expected 4xx validation/auth responses so `error.message` / `error.context` stay meaningful in hub-logs UI.

**Recommended handler pattern (no return wrapping):**

```go
logger.Error().
    Str("nik_pegawai", request.NIK).
    Str("document_path", path).
    Err(err).
    Msg("merge document file fetch failed")
return err
```

**When Echo's global HTTPErrorHandler writes the JSON after the wrapper** (common on 500):

```go
accesslog.SetErrorResponse(c, map[string]interface{}{
    "success": false,
    "message": "Internal Server Error",
    "meta":    meta,
})
```

**Example error event:**

```json
{
  "status_code": 500,
  "error": {
    "message": "merge document file fetch failed",
    "cause": "failed to stat file: The specified key does not exist.",
    "context": {
      "document_path": "/asset/file/doc.pdf",
      "nik_pegawai": "P-2024-01"
    },
    "response": {
      "success": false,
      "message": "Internal Server Error",
      "meta": {
        "status": 500,
        "service": "gateway-service"
      }
    }
  }
}
```

### Sensitive data redaction

Values are replaced with `[REDACTED]` in request parameters, metadata, response bodies and error context, including fields inside structs. Matching ignores case, `-` and `_`.

Built-in keys: `password`, `new_password`, `old_password`, `current_password`, `confirm_password`, `password_confirmation`, `token`, `access_token`, `refresh_token`, `id_token`, `document_token`, `authorization`, `proxy_authorization`, `cookie`, `set_cookie`, `grpcgateway_authorization`, `grpcgateway_cookie`, `secret`, `client_secret`, `private_key`, `api_key`, `x_api_key`, `x_ingest_key`, `access_code`, `otp`, `pin`.

Variants of these are redacted too: any key containing `password`, `passwd`, `secret` or `token` (`password_new`, `secret_key`), and any key with `otp`, `otps`, `pin` or `pins` as a whole word, split on `_`, `-` and camelCase (`code_otp`, `newPin`, but not `mapping_id`). This also hides harmless fields such as `token_expired_at`.

Add more with `RedactKeys` or `RedactMatch`. Free text is **not** scanned: error messages, causes and non-JSON bodies are logged as they are.

### Size limits

Bodies are redacted first and then limited. A body over the limit becomes `{"_truncated": true, "_raw": "..."}`. An HTTP body over `Capture.MaxCaptureBytes` (1 MiB), or malformed JSON, becomes `{"_truncated": true, "_omitted": "..."}`.

## Actor fields

By default (all names are configurable) actor identity is aligned with **nuha-auth** JWT claims (`userID`, `email`, `name`) and the context keys set by auth middleware in hub/CRM services.

| Actor JSON field | Primary source | Fallback |
|------------------|----------------|----------|
| `user_id` | Token (`userID`, `sub`, `id`, `user_id`) | Context `userID`, `claims` |
| `user_email` | Token `email` | Context `email`, request body, response |
| `user_name` | Token `name` / `username` | Context `name`, response `data.user` |
| `user_uuid` | Response `data.user.uid` or `.uuid` | Not in JWT |
| `attributes` | `Actor.Attributes`, `AttributeResolver` (v0.4.5+) |
| `tenant_hub_id` | `TenantResolver` | `tenant-hub-id` / `x-tenant-hub-id` header, `Actor.TenantClaims` |
| `user_uuid` | `Actor.UUIDClaims` | Derived by hub-logs-service |
| `code_hospital`, `client_key` | Your extractor | Derived by hub-logs-service |

Auth middleware should set context before activity log capture:

```go
// nuha-auth HTTP middleware sets:
c.Set("claims", claims)
c.Set("userID", claims["userID"])
c.Set("email", claims["email"])
```

### Flexible actor attributes (v0.4.5+)

The fixed actor fields cover the common case. Anything else an application knows about its caller (employee number, role, company) goes into `actor.attributes`, a flat `map[string]string`. The package never needs to change for a new application. Declare where each value comes from:

```go
Actor: accesslog.ActorConfig{
    TokenHeaders: []string{"token", "Authorization"},
    ContextKeys:  accesslog.ContextKeys{Tenant: "tenant_id"}, // verified tenant set by middleware
    Attributes: map[string]accesslog.AttributeSource{
        "nik":  {Claims: []string{"nik_pegawai"}},
        "role": {Claims: []string{"kode_role"}},
        "site": {Headers: []string{"x-site"}}, // header: hint only
    },
},
```

Sources are tried in this order: token claims, the `claims` map from middleware, context keys, headers. For values only code can derive, use `ClientConfig.AttributeResolver(info)`; `RequestInfo.Request` holds the unary gRPC message, so `TenantResolver` and `AttributeResolver` can read fields such as a tenant ID that travels in the message.

Tenant order (v0.4.5): `TenantResolver`, then claims and context key, then headers (`tenant-hub-id`, `x-tenant-hub-id`, `x-tenant-id`). Before v0.4.5 a header overrode every other source. Hub-logs-service and fe-hub-logs must store and display `actor.attributes`.

### Derived by hub-logs-service

This package does not read bodies. When showing an event, hub-logs-service fills empty actor fields from the request body (`email`, `client_key`, `identifier`, `identifier_hospital`, `code_hospital`) and, for successful requests, from `data.user` in the response.

## Example event payload

```json
{
  "service": "hub-user-service",
  "module": "user",
  "handler": "GetByID",
  "method": "GET",
  "path": "/api/users/42",
  "route": "/api/users/:id",
  "status_code": 200,
  "duration_ms": 38,
  "request_params": {
    "query": {
      "page": "1"
    },
    "path_params": {
      "id": "42"
    }
  },
  "response_body": {
    "success": true,
    "data": { "id": 42, "name": "Jane Doe" }
  },
  "actor": {
    "user_email": "admin@example.com"
  },
  "timestamp": "2026-09-02T10:00:00Z"
}
```

## Multiple modules in one service

Use a different module tag per controller:

```go
userWrap := logClient.GroupWrapper("user")
orgWrap  := logClient.GroupWrapper("organization")

api.Group("/users").GET("/:id", userWrap(ctrl.GetByID))
api.Group("/orgs").GET("/:id", orgWrap(orgCtrl.GetByID))
```

## Public vs protected routes

Wrap only the routes you want logged:

```go
// Public — no auth, still logged
api.GET("/health", wrap(ctrl.Health))

// Protected — auth middleware runs first, then logging wrapper
protected := api.Group("", authMiddleware)
protected.POST("/users", wrap(ctrl.Create))
```

Recommended middleware order:

```go
protected := api.Group("")
protected.Use(authMiddleware)       // sets user context first
protected.GET("/users/:id", wrap(ctrl.GetByID))  // wrap at route level
```

## Troubleshooting

| Symptom | Likely cause |
|---------|--------------|
| No logs in Redpanda | Check `HUB_INGESTION_URL`, hub-ingestion-service running, `INGEST_API_KEY` match |
| `activity log ingestion URL not configured` | `HUB_INGESTION_URL` is empty |
| `failed to send activity log` | Network error or hub-ingestion-service down — check service logs |
| Missing request body | Body must be readable; client caches body before handler runs |
| Missing actor fields | Auth middleware must set Echo context keys before handler |
| Missing error message in access log | Use `github.com/aprp19/pkg-nuha-log/logger` (not raw zerolog) and ensure accesslog interceptor/wrapper is registered |
| Missing 500 response JSON in access log | Echo HTTPErrorHandler may run after wrapper — use `SetErrorResponse` or write JSON before returning |

## API reference

```go
// Error capture (HTTP)
accesslog.LogError(c, err, "human message", "key", "value") // logs + sets access log error
accesslog.SetErrorMessage(c, "human message")
accesslog.SetErrorContext(c, "nik_pegawai", request.NIK)
accesslog.SetErrorResponse(c, errorPayload) // when global error handler writes outside wrapper

// Error capture (gRPC)
ctx = accesslog.SetErrorMessageContext(ctx, "human message")
ctx = accesslog.SetErrorContextContext(ctx, "key", "value")
```

```go
// Create client
client := accesslog.NewClient(accesslog.ClientConfig{
    IngestionURL:     string  // required
    ServiceName:      string  // required — e.g. "hub-user-service"
    IngestAPIKey:     string  // optional
    MaxResponseBytes: int     // optional, default 65536
    HTTPClient:       *http.Client // optional
    // see Configuration options for the rest
})
defer client.Shutdown(ctx)

// Wrap all handlers in a module
wrap := client.GroupWrapper("module-name")
router.GET("/path", wrap(handler))

// Wrap a single handler
router.GET("/path", client.Wrap("module-name", handler))

// gRPC interceptors
unaryInterceptor := client.UnaryServerInterceptor("organization")
streamInterceptor := client.StreamServerInterceptor("organization")

// Distributed trace propagation (v0.3.0+)
traceClientInterceptor := accesslog.UnaryClientInterceptor() // attach on outbound gRPC dials
streamClientInterceptor := accesslog.StreamClientInterceptor()
accesslog.InjectHTTPOutgoing(req)                          // attach on outbound HTTP requests
```

## Related

- **[AGENTS.md](../AGENTS.md)** — AI integration playbook
- **hub-ingestion-service** — receives events at `POST /api/logs`, publishes to Redpanda
- **nuha-backend reference** — `src/open-api/common/open-api-access-log.*` (PostgreSQL version)
