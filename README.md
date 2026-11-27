# pkg-nuha-log

Shared Go module for **activity logging** in Nuha Hub / CRM services. Captures HTTP (Echo) and gRPC request/response metadata and sends events async to **hub-ingestion-service** (`POST /api/logs`).

> **For AI-assisted integration**, read **[AGENTS.md](AGENTS.md)** first.

## Install

In your **producer** service (not hub-ingestion / hub-consumer):

```bash
go get github.com/aprp19/pkg-nuha-log@v0.3.1
```

```go
import "github.com/aprp19/pkg-nuha-log/accesslog"
```

## Quick start

```go
logClient := accesslog.NewClient(accesslog.ClientConfig{
    IngestionURL: os.Getenv("HUB_INGESTION_URL"),
    ServiceName:  "hub-user-service",
    IngestAPIKey: os.Getenv("INGEST_API_KEY"),
})

wrap := logClient.GroupWrapper("user")
api.GET("/users/:id", wrap(ctrl.GetByID))
```

gRPC (auth outer, activity log inner):

```go
grpc.ChainUnaryInterceptor(
    middleware.GRPCAuthInterceptor(cfg),
    logClient.UnaryServerInterceptor("organization"),
)
```

Downstream gRPC (trace propagation, v0.3.0+):

```go
grpc.WithChainUnaryInterceptor(
    accesslog.UnaryClientInterceptor(),
    grpcpkg.AuthClientInterceptor(),
)
```

## Structured errors (v0.2.1+)

Failed requests include a nested `error` object (`message`, `cause`, `context`, `response`). Wire the logger so `Error()` calls inside a request are auto-captured:

```go
// pkg/logger/logger.go
import nuhalog "github.com/aprp19/pkg-nuha-log/logger"

var Error = nuhalog.Error // Info/Warn/Debug can stay on zerolog
```

```go
logger.Error().Str("user_uid", uid).Err(err).Msg("failed to update profile")
return utils.ErrorResponse(ctx, http.StatusInternalServerError, "...", err.Error(), "500")
```

**5xx-only rule:** log server failures (HTTP `>= 500`, gRPC `codes.Internal` / `Unknown`). Do not emit `logger.Error` for routine 4xx client errors. Hub producers centralize HTTP 5xx in `pkg/utils.ErrorResponse` — see [AGENTS.md](AGENTS.md).

Explicit helpers still work: `accesslog.SetErrorMessage`, `SetErrorResponse`, `LogError`.

## Environment variables

| Variable | Required | Description |
|----------|----------|-------------|
| `HUB_INGESTION_URL` | yes (producers) | Base URL of hub-ingestion-service |
| `INGEST_API_KEY` | no | Sent as `X-Ingest-Key` header |

## Updating the library

Tag a release in this repo, prime the Go proxy (see AGENTS.md), then in consumers:

```bash
go get github.com/aprp19/pkg-nuha-log@v0.3.1
go mod tidy && go build ./...
```

Bump **hub-ingestion-service** and **hub-consumer-service** when `AccessLogEvent` JSON shape changes.

## Repository layout

```
accesslog/   Activity log client (HTTP + gRPC), event types
logger/      Zerolog Error() wrapper → accesslog error bag (use in producers)
internal/    activityctx, shared helpers (not a public import path)
```

## Hub vs CRM

| Role | Services | pkg-nuha-log usage |
|------|----------|-------------------|
| Producers | hub-gateway, hub-organization, hub-user, hub-logs, nuha-auth | accesslog interceptors + `logger.Error` wiring |
| Consumers | hub-ingestion, hub-consumer | import `accesslog.AccessLogEvent` only — no logger migration |
| Deferred | crm-* | integrate when adopting accesslog |

## Related

- **[AGENTS.md](AGENTS.md)** — integration playbook, trace/actor checklists, logger migration table
- **[accesslog/README.md](accesslog/README.md)** — event fields, troubleshooting
- **hub-ingestion-service** — ingestion gateway → Redpanda
- Remote: `https://github.com/aprp19/pkg-nuha-log.git`