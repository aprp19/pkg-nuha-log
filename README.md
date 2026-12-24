# pkg-nuha-log

Activity logging for Go services. It records who did what on each **Echo (HTTP)** and **gRPC** request, hides secrets, and sends the event in the background to **hub-ingestion-service**.

Built for multi-tenant SaaS and on-premise installations.

```bash
go get github.com/aprp19/pkg-nuha-log@v0.5.0
```

Requires Go 1.25 or later.

> **Adding this to a service?** Follow **[docs/INTEGRATE.md](docs/INTEGRATE.md)**: a prompt for your AI agent and the steps you do by hand.
>
> **Hub or CRM service?** Go straight to **[Part 3](docs/INTEGRATE.md#part-3--hub-and-crm-services)**: exact files and code for the shared template.
>
> **Upgrading from v0.3.x?** Deploy the log pipeline first, then read **[docs/UPGRADE-v0.4.0.md](docs/UPGRADE-v0.4.0.md)**.

## How it works

```mermaid
flowchart LR
  app["Your service<br/>pkg-nuha-log"] -->|"POST /api/logs"| ingestion["hub-ingestion-service"]
  ingestion --> redpanda["Redpanda"]
  redpanda --> consumer["hub-consumer-service"]
  consumer --> clickhouse[("ClickHouse")]
  clickhouse --> logs["hub-logs-service"]
  logs --> ui["fe-hub-logs"]
```

This package only **captures, redacts and sends**. hub-logs-service reads, derives and validates the events.

## Quick start

### 1. Create one client

```go
import "github.com/aprp19/pkg-nuha-log/accesslog"

logClient := accesslog.NewClient(accesslog.ClientConfig{
    IngestionURL: os.Getenv("HUB_INGESTION_URL"),
    ServiceName:  "billing-service",
    IngestAPIKey: os.Getenv("INGEST_API_KEY"),
    Source: accesslog.Source{
        Environment: os.Getenv("APP_ENV"),
        Deployment:  os.Getenv("DEPLOYMENT_MODE"), // "saas" or "onpremise"
        InstanceID:  os.Getenv("INSTANCE_ID"),     // unique per installation
        Version:     os.Getenv("APP_VERSION"),
    },
})
```

The library reads no environment variables itself. The names above are the convention used by hub services.

### 2. Log requests

HTTP: wrap handlers after your auth middleware.

```go
wrap := logClient.GroupWrapper("invoice")

protected := api.Group("", authMiddleware)
protected.GET("/invoices/:id", wrap(ctrl.GetByID))
```

gRPC: auth first, activity log second.

```go
grpcServer := grpc.NewServer(
    grpc.ChainUnaryInterceptor(authInterceptor, logClient.UnaryServerInterceptor("invoice")),
    grpc.ChainStreamInterceptor(logClient.StreamServerInterceptor("invoice")),
)
```

### 3. Flush on shutdown

After your servers have stopped:

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
err := logClient.Shutdown(ctx)
```

## What an event contains

| Group | Fields |
|-------|--------|
| Request | `service`, `module`, `handler`, `method`, `path`, `route`, `transport`, `request_params`, `request_id` |
| Result | `status_code`, `grpc_code`, `response_body` on success, `duration_ms` or `duration_us`, payload sizes |
| Failure | `error`: `type`, `message`, `cause`, `context`, `response`, and `stack` for panics |
| Who | `actor`: user and tenant; `client`: IP and user agent, only if enabled |
| Where | `source`: environment, deployment, installation, region, version, host |
| Tracing | `trace_id`, `span_id`, `parent_span_id` |

Field details and an example payload: [accesslog/README.md](accesslog/README.md).

## Trace calls between services

Add the client interceptors to every outbound gRPC connection:

```go
grpc.WithChainUnaryInterceptor(accesslog.UnaryClientInterceptor()),
grpc.WithChainStreamInterceptor(accesslog.StreamClientInterceptor()),
```

For outbound HTTP, create the request with the incoming context, then call `accesslog.InjectHTTPOutgoing(req)`.

## Capture error details

Use the library's `Error` logger, and the message and fields are added to the event:

```go
import logger "github.com/aprp19/pkg-nuha-log/logger"

logger.Error().Str("invoice_id", id).Err(err).Msg("failed to load invoice")
```

Log server failures only (HTTP 500 and above, gRPC `Internal` or `Unknown`).

## Record log lines

Off by default. Shows what was logged while a request was handled:

```go
log.Logger = log.Output(logger.CaptureLines(zerolog.ConsoleWriter{Out: os.Stderr})) // pkg-nuha-log/logger

accesslog.ClientConfig{Logs: accesslog.LogsConfig{Enabled: true}}
```

Log messages are **not** redacted. Read [Log lines on each request](accesslog/README.md#log-lines-on-each-request) before turning it on.

## Security and privacy

- Passwords, tokens, secrets, cookies, API keys, OTPs and PINs are **redacted before the event leaves your service**. Add your own with `RedactKeys`.
- Redaction works on field names. **Error messages and non-JSON text are not scanned**, so keep secrets out of them.
- By default the actor is read from the JWT **without verifying it**. With public routes, or cookie or API-key logins, set `Actor.Priority: accesslog.ActorPriorityContext` or supply a verifying `Actor.ClaimsParser`.
- Caller IP and user agent are off unless you set `Capture.ClientInfo`.

## Configuration

Only `ServiceName` and a destination are required.

| To change | Use |
|-----------|-----|
| Login and tenant detection | `Actor`, `TenantResolver`, `ActorExtractor`, `HTTPActorExtractor` |
| What is recorded, and size limits | `Capture`, `MaxResponseBytes` |
| Which requests are logged | `Skip`, `SkipMethods`, `Disabled` |
| Redaction | `RedactKeys`, `RedactMatch` |
| Log lines of each request | `Logs` |
| Delivery | `Sender`, `QueueSize`, `Workers`, `MaxRetries`, `SendTimeout`, `OnError` |

All options and defaults: [accesslog/README.md](accesslog/README.md#configuration-options).

## Delivery guarantees

Logging never blocks a request. Events wait in an **in-memory** queue (1,000 by default) and are retried 3 times. They are dropped if the queue fills, retries run out, or the process stops during an outage.

For on-premise sites that send to a central service, raise `MaxRetries` and `QueueSize`, or implement `Sender` with durable storage.

## Limits

- Frameworks: Echo v4 and gRPC. Gin, Fiber and plain `net/http` handlers are not supported.
- Rejections by middleware that runs before the HTTP wrapper are not logged.
- HTTP bodies and gRPC unary messages over 1 MiB are omitted by default.

## Development

```bash
go vet ./...
go test ./...
go test ./accesslog -run '^$' -bench .                               # capture cost
go test ./accesslog -run '^$' -fuzz FuzzRedactRawJSON -fuzztime 60s  # redaction
```

| Path | Content |
|------|---------|
| `accesslog/` | Client, interceptors, redaction, event types |
| `logger/` | Zerolog `Error()` wrapper that feeds the event |
| `internal/` | Request scope and error capture |
| `docs/` | Integration and upgrade guides |

When the event JSON changes, also update the consumer's event struct, the hub-logs-service schema and reading code, and the UI. The release checklist is in [AGENTS.md](AGENTS.md).

## Documentation

| Document | For |
|----------|-----|
| [docs/INTEGRATE.md](docs/INTEGRATE.md) | Adding the package to a service, with a [hub and CRM recipe](docs/INTEGRATE.md#part-3--hub-and-crm-services) |
| [docs/UPGRADE-v0.4.0.md](docs/UPGRADE-v0.4.0.md) | Upgrading and deployment order |
| [docs/HRIS.md](docs/HRIS.md) | HRIS agent playbook (tenant and actor attributes) |
| [accesslog/README.md](accesslog/README.md) | All options, fields and troubleshooting |
| [AGENTS.md](AGENTS.md) | Working on the library |
| [Releases](https://github.com/aprp19/pkg-nuha-log/releases) | What changed in each version |
