# AGENTS.md — Activity log integration playbook

**Adding activity logging to a service? Follow [docs/INTEGRATE.md](docs/INTEGRATE.md)** — it has the step-by-step agent playbook and the developer's manual checklist. This file is the reference for working on the library itself.

**Hub and CRM services: use the exact files and code in [Part 3 of INTEGRATE.md](docs/INTEGRATE.md#part-3--hub-and-crm-services).** All of them share one template.

**HRIS services (on-premise, multi-tenant): follow [docs/HRIS.md](docs/HRIS.md).**

For human-readable reference, see [README.md](README.md) and [accesslog/README.md](accesslog/README.md).

## When to use this

Add this module to the target service via `go get`. Wire HTTP and/or gRPC interceptors. Changes to the client happen **in this repo** — tag releases and update consumers with `go get ...@vX.Y.Z`.

## Prerequisites

- Go 1.25+
- hub-ingestion-service running and reachable
- Env vars: `HUB_INGESTION_URL`, optional `INGEST_API_KEY`
- Target service has Echo (HTTP) and/or gRPC server
- Git access to `https://github.com/aprp19/pkg-nuha-log.git`

## Install checklist

1. Add the module to the target service (**v0.5.0+**; deploy the pipeline services first, see [docs/UPGRADE-v0.4.0.md](docs/UPGRADE-v0.4.0.md)):

   ```bash
   go get github.com/aprp19/pkg-nuha-log@v0.5.0
   ```

2. Import in Go code:

   ```go
   import "github.com/aprp19/pkg-nuha-log/accesslog"
   ```

3. Run `go mod tidy && go build ./...`

## HTTP integration (Echo)

### 1. Initialize client at startup

```go
logClient := accesslog.NewClient(accesslog.ClientConfig{
    IngestionURL: os.Getenv("HUB_INGESTION_URL"),
    ServiceName:  "crm-organization-service",
    IngestAPIKey: os.Getenv("INGEST_API_KEY"),
    Source: accesslog.Source{
        Environment: os.Getenv("APP_ENV"),
        Deployment:  os.Getenv("DEPLOYMENT_MODE"), // "saas" or "onpremise"
        InstanceID:  os.Getenv("INSTANCE_ID"),
    },
})
```

After the servers stop, call `logClient.Shutdown(ctx)` to flush queued events. All other options (auth, redaction, capture, filtering, delivery) are listed in [accesslog/README.md](accesslog/README.md#configuration-options).

### 2. Wrap routes per module

```go
wrap := logClient.GroupWrapper("organization")
api.GET("/users/:id", wrap(ctrl.GetByID))
```

### 3. Middleware order

Auth middleware must run **before** the activity log wrapper so actor context is set:

```go
protected := api.Group("")
protected.Use(authMiddleware)  // sets userID, email, name in context
protected.GET("/users/:id", wrap(ctrl.GetByID))
```

## gRPC integration (unary + stream)

**Order matters:** auth outer, activity log inner.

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

### Module naming

| Service | Module tag |
|---------|------------|
| crm-gateway-service | `"gateway"` |
| crm-access-service | `"access"` |
| crm-organization-service | `"organization"` |
| crm-client-service | `"client"` |
| crm-implementation-service | `"implementation"` |
| crm-ingestion-service | `"ingestion"` |
| crm-lead-service | `"lead"` |
| crm-notification-service | `"notification"` |
| crm-report-service | `"report"` |
| hub-gateway-service | per route module (e.g. recruitment) + gRPC `"gateway"` |
| hub-organization-service | `"organization"` |
| hub-user-service | `"user"` |
| hub-logs-service | `"logs"` |
| nuha-auth (Go module `hub-auth`) | `"auth"` |

## CRM-specific patterns

Step-by-step wiring for every CRM service: [INTEGRATE.md, Part 3](docs/INTEGRATE.md#part-3--hub-and-crm-services).

### Gateway (crm-gateway-service)

Create one client in `internal/server/server.go`. Use it for the HTTP groups and pass it to `internal/bootstrap/grpc.go`, with module `"gateway"`. WebSocket and SSE routes are left out with `Skip`.

### Organization dispatch RPC (request_code)

For messages implementing `GetRequestCode() string`:

- Event `request_code` is set automatically (e.g. `CREATE_ORGANIZATION`)
- Event `handler` becomes `ConnectOrganizationCrm/CREATE_ORGANIZATION`

### Streaming uploads (UploadFile)

- First message metadata captured; chunk count + total bytes logged
- Raw chunk bytes are **never** logged

## Event contract

Events POST to `{HUB_INGESTION_URL}/api/logs` as JSON (`AccessLogEvent`). See [accesslog/README.md](accesslog/README.md) for field reference.

Sensitive keys (passwords, tokens, secrets, cookies, OTPs and more) are redacted; extend with `ClientConfig.RedactKeys`. Full list: [accesslog/README.md](accesslog/README.md#sensitive-data-redaction).

## Log lines on each request (v0.5.0+)

Opt-in: wrap zerolog's writer with `logger.CaptureLines` and set `ClientConfig.Logs.Enabled`. See [accesslog/README.md](accesslog/README.md#log-lines-on-each-request). Messages are not redacted.

## Structured error capture

Failed requests emit a nested `error` object with `message`, `cause`, `context`, and `response` instead of flat `error_message`. Success responses still use top-level `response_body`.

**Auto-capture (v0.2.1+):** use `github.com/aprp19/pkg-nuha-log/logger` — existing `logger.Error().Str(...).Msg(...)` before `return err` fills `error.message` and `error.context` automatically when the accesslog interceptor/wrapper is registered. No per-return helpers required.

```go
logger.Error().
    Str("nik_pegawai", request.NIK).
    Str("document_path", path).
    Err(err).
    Msg("merge document file fetch failed")
return err
```

Explicit opt-in still works: `accesslog.LogError`, `SetErrorMessage`, `SetErrorResponse` (HTTP), `SetErrorMessageContext` (gRPC).

When Echo's global HTTPErrorHandler formats 500 JSON outside the wrapper, call `accesslog.SetErrorResponse(c, payload)` from the error handler.

**Migration from v0.1.x:** `error_message` → `error.cause` / `error.message`; error JSON → `error.response`.

### Producer logger wiring (hub services, v0.3.1+)

Accesslog must be registered **and** application code must use `github.com/aprp19/pkg-nuha-log/logger` for `Error()` logs during a request (or a `pkg/logger` wrapper that delegates `Error` to it). Info/Warn/Debug can stay on raw zerolog.

**1. `pkg/logger/logger.go` wrapper (recommended)**

```go
import nuhalog "github.com/aprp19/pkg-nuha-log/logger"

var (
    Info  = log.Info
    Error = nuhalog.Error
    Warn  = log.Warn
    Debug = log.Debug
    Fatal = log.Fatal
)
```

**Alternative:** import `github.com/aprp19/pkg-nuha-log/logger` directly in handlers (used in hub-user-service).

**2. HTTP 5xx baseline — `pkg/utils.ErrorResponse`**

Auto-capture human-readable `error.message` for server failures without logging every 4xx:

```go
func ErrorResponse(ctx echo.Context, statusCode int, message, reason, codeStatus string) error {
    if statusCode >= 500 {
        logger.Error().Str("reason", reason).Msg(message)
    }
    // ... build JSON envelope ...
}
```

Do **not** call `logger.Error` for 400/404/401 client errors — avoids polluting `error.context` on expected validation failures.

**3. gRPC Internal / Unknown only**

Before `status.Error(codes.Internal, ...)` (when `err != nil`):

```go
logger.Error().Err(err).Str("user_uid", req.UserUid).Msg("failed to get user profile")
return nil, status.Error(codes.Internal, "failed to get user profile")
```

Do **not** log before `InvalidArgument`, `NotFound`, `Unauthenticated`, etc.

**4. Paths that bypass `ErrorResponse`**

Handlers that return `ctx.JSON(http.StatusInternalServerError, ...)` must call `logger.Error().Err(err).Msg(...)` explicitly before the JSON write.

**5. Hub producer status (logger + 5xx capture)**

| Service | `Error` wiring | 5xx `ErrorResponse` | gRPC Internal logging |
|---------|----------------|---------------------|------------------------|
| hub-gateway-service | `pkg/logger` → nuhalog | yes | as needed per handler |
| hub-organization-service | `pkg/logger` → nuhalog | yes | yes (`grpc/server.go`) |
| hub-user-service | direct `pkg-nuha-log/logger` | yes | yes (`grpc/server.go`) |
| hub-logs-service | `pkg/logger` → nuhalog | yes | as needed |
| nuha-auth | `pkg/logger` → nuhalog | yes (`statusCode >= 500`) | yes (`google-auth/grpc`) |
| hub-ingestion-service | N/A (consumer) | N/A | N/A |
| hub-consumer-service | N/A (consumer) | N/A | N/A |
| crm-gateway, crm-access, crm-organization | not yet: on v0.3.x, `pkg/logger.Error` is raw zerolog | no | — |
| other crm-* services | accesslog not integrated yet | — | — |

CRM status as of 2026-12-24. Update a row when its service follows [INTEGRATE.md, Part 3](docs/INTEGRATE.md#part-3--hub-and-crm-services).

### Logger verification (producers)

- [ ] Failed **500** HTTP request → event has `error.message`, `error.response`, and optional `error.context` from `logger.Error().Str(...)`
- [ ] Failed **400** HTTP request → `error.cause` / response body only; **no** auto-captured `error.message` from logger (unless explicitly set)
- [ ] gRPC **Internal** → `error.message` populated from `logger.Error().Msg()` before return
- [ ] `go build ./...` in the service

## Release checklist

On every release (patch, minor, or major):

1. Tag and push pkg-nuha-log (e.g. `v0.2.0`)
2. **Prime proxy.golang.org and sum.golang.org** — new tags are not auto-cached; run from any directory *except* this repo (cannot `go get` the main module from itself):
   ```bash
   go get github.com/aprp19/pkg-nuha-log@vX.Y.Z
   ```
   Verify both return 200 before updating consumers:
   - `https://proxy.golang.org/github.com/aprp19/pkg-nuha-log/@v/vX.Y.Z.info`
   - `https://sum.golang.org/lookup/github.com/aprp19/pkg-nuha-log@vX.Y.Z`

   If a version was requested before the tag existed, the proxy may cache a 404 for up to ~30 minutes — wait and retry, or temporarily use `GOPROXY=direct`.

   A GitHub Action (`.github/workflows/prime-go-proxy.yml`) runs this automatically on tag push.

On every release that changes `AccessLogEvent` / `AccessLogError` in `accesslog/event.go`:

3. Add the field to the event struct and INSERT in **hub-consumer-service** (`repository/access_log_event.go`, `access_log_writer.go`)
4. In **hub-logs-service**, add the column in a new `internal/schema/clickhouse/NNN_*.sql` file (and `scripts/clickhouse/`), then scan, map and expose it
5. Update **fe-hub-logs** to show it
6. Deploy hub-logs-service, then hub-consumer-service, then producers
7. Verify `POST /api/logs` with a sample event → `202 Accepted`, and that the field appears in the UI

hub-ingestion-service forwards events unchanged and imports nothing from this module.

Producer services can use `go get github.com/aprp19/pkg-nuha-log@latest` after tagging.

## Do NOT

- Talk to Redpanda directly from producer services
- Block handlers waiting for ingest response (send is async fire-and-forget)
- Log raw file chunk content in streaming RPCs
- Put business logic inside interceptors
- Decode, derive from or validate event bodies in this package; that belongs to hub-logs-service

## Verification checklist

- [ ] `go build ./...` passes in target service
- [ ] `HUB_INGESTION_URL` points to running hub-ingestion-service
- [ ] HTTP and/or gRPC call produces `POST /api/logs` → `202 Accepted`
- [ ] Event has `service`, `module`, `handler`, `path`, `transport`
- [ ] Producers: `pkg/logger.Error` (or direct import) delegates to `pkg-nuha-log/logger`
- [ ] Producers: 5xx path emits nested `error.message` (see logger verification above)

## Actor extraction (nuha-auth aligned, v0.3.1+)

**Primary source:** nuha-auth JWT payload parsed from the Bearer token (`jwt.ParseUnverified` — **logging only**; auth middleware must still validate signatures).

| Transport | Token source |
|-----------|--------------|
| gRPC | Incoming metadata `authorization: Bearer <token>` |
| HTTP | `Authorization` header, then `nuha_session` / `session` cookies |

Claims mapped to actor: `userID` → `user_id`, `email` → `user_email`, `name` → `user_name`.

**Merge order (default):** JWT claims (primary) → context keys (`userID`, `email`, `name`) → tenant headers. This package does not read bodies; hub-logs-service derives actor fields from them. Set `Actor.Priority: accesslog.ActorPriorityContext` to trust auth middleware first.

**UUID** comes from `Actor.UUIDClaims`, or is derived by hub-logs-service from `data.user.uid` / `.uuid`.

**Do NOT** use `ParseUnverified` for authorization — only accesslog actor capture may parse the token payload without signature verification.

Adjust names, token sources or signature verification with `ClientConfig.Actor`. For exotic auth (payment static token, chatbot cookie-only sessions) use `HTTPActorExtractor` (replaces HTTP extraction) or `ActorExtractor` (replaces gRPC extraction; on HTTP its non-empty fields win).

## Distributed trace correlation (v0.3.0+)

Each HTTP/gRPC access log entry **is** one span. Logs that share the same `trace_id` form one distributed trace in hub-logs-service and fe-hub-logs.

### Fields on every event

| Field | Description |
|-------|-------------|
| `trace_id` | 32-char hex trace ID (shared across all hops) |
| `span_id` | 16-char hex span ID for **this hop** |
| `parent_span_id` | Caller's span ID from inbound W3C `traceparent` (empty on trace root) |

### Automatic inbound capture

HTTP wrapper and gRPC server interceptors read W3C `traceparent`:

- HTTP header: `traceparent`
- gRPC metadata key: `traceparent`

Format: `00-{32-hex-trace-id}-{16-hex-span-id}-{2-hex-flags}`

If no valid `traceparent` is present, a **new trace** is started for this hop (single-service trace).

No handler changes required for inbound capture.

### Gateway — HTTP entry + gRPC outbound

Register server-side logging as usual. Add the pkg-nuha-log **client interceptor** on every downstream gRPC dial:

```go
import "github.com/aprp19/pkg-nuha-log/accesslog"

conn, err := grpc.NewClient(
    cfg.OrganizationService.GRPCAddress,
    grpc.WithTransportCredentials(insecure.NewCredentials()),
    grpc.WithChainUnaryInterceptor(
        accesslog.UnaryClientInterceptor(),
        grpcpkg.AuthClientInterceptor(), // your existing auth interceptor
    ),
)
```

Browser/API clients may send `traceparent`; the gateway reuses it or creates a new trace, then forwards **this hop's** span on outbound calls.

### Middle service — gRPC server + client

Any service that **calls another service** needs both server logging (inbound) and client propagation (outbound):

```go
grpcServer := grpc.NewServer(
    grpc.ChainUnaryInterceptor(
        middleware.GRPCAuthInterceptor(cfg),
        logClient.UnaryServerInterceptor("organization"),
    ),
)

downstreamConn, _ := grpc.NewClient(
    cfg.DownstreamService.GRPCAddress,
    grpc.WithTransportCredentials(insecure.NewCredentials()),
    grpc.WithChainUnaryInterceptor(
        accesslog.UnaryClientInterceptor(),
        grpcpkg.AuthClientInterceptor(),
    ),
)
```

### Leaf service — server only

Bump to v0.3.0+ and register the gRPC server interceptor (or HTTP wrapper). No client interceptor unless the service also calls others.

### HTTP outbound (REST calls to other services)

```go
req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
accesslog.InjectHTTPOutgoing(req)
```

Uses trace context from the current request scope.

### Multi-hop chain (gateway → service 1 → service 2)

| Hop | Access log | Outbound |
|-----|------------|----------|
| Gateway | `trace_id=T`, `span_id=G`, `parent=""` | gRPC metadata `traceparent=00-T-G-01` |
| Service 1 | `trace_id=T`, `span_id=S1`, `parent=G` | gRPC metadata `traceparent=00-T-S1-01` |
| Service 2 | `trace_id=T`, `span_id=S2`, `parent=S1` | *(leaf — nothing)* |

**Rule:** Every hop that calls another service must forward `traceparent`, not just the gateway.

### Trace verification checklist

- [ ] hub-ingestion + hub-consumer bumped to v0.3.0+ and deployed
- [ ] Entry gateway has `UnaryClientInterceptor()` on all downstream gRPC dials
- [ ] Middle services have client interceptor on outbound gRPC dials
- [ ] Chained request produces N access logs with the same `trace_id`
- [ ] `GET /logs?trace_id=<T>` returns all hops
- [ ] `GET /traces/<T>` in hub-logs-service returns N spans with correct `parent_span_id` chain

### Release checklist (v0.3.0)

Follow the standard minor-release flow above. Additionally:

1. Verify sample event with `trace_id`, `span_id`, `parent_span_id` → `POST /api/logs` → `202 Accepted`
2. Verify hub-consumer persists trace fields to MongoDB (`trace_id`, `span_id`, `parent_span_id`)

### Do NOT

- Generate a new `trace_id` on internal hops when a valid inbound `traceparent` exists
- Put trace propagation in business handlers — use gRPC client interceptors or `InjectHTTPOutgoing`
- Expect DB/internal sub-spans — access-log correlation is one span per service hop (optional OTel later)
