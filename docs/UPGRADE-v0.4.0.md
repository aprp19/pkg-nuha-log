# Upgrading to v0.4.0

## Who does what

| Component | Responsibility |
|-----------|----------------|
| pkg-nuha-log | Captures requests, redacts secrets, limits size, sends |
| hub-ingestion-service | Checks that the body is a JSON object and forwards it unchanged |
| hub-consumer-service | Stores events in ClickHouse |
| hub-logs-service | Owns the schema; reads, derives and validates events |
| fe-hub-logs | Shows them |

Redaction stays in the package so that secrets never leave the producing application.

## Deployment order

1. **hub-logs-service.** At startup it adds the new ClickHouse columns (`003_event_source.sql`). Existing rows keep empty values.
2. **hub-consumer-service.** Its inserts fail without the new columns.
3. **hub-ingestion-service.**
4. **fe-hub-logs**, at any point after step 1.
5. **Producers**, one at a time, after steps 1 to 3.

hub-ingestion-service and hub-consumer-service no longer import this package, so they need no version bump for this or later releases. A new event field needs changes only in the consumer's event struct and hub-logs-service.

## Check after deploying

Send a sample event to `POST /api/logs`, expect `202 Accepted`, then find it in the UI and confirm the source section:

```json
{
  "service": "billing-service",
  "module": "billing",
  "method": "GET",
  "path": "/api/invoices",
  "status_code": 200,
  "source": {
    "environment": "production",
    "deployment": "onpremise",
    "instance_id": "site-001"
  },
  "request_id": "check-001",
  "timestamp": "2026-12-01T10:00:00.000Z"
}
```

If you filter large volumes by installation, consider a ClickHouse skip index on `source_instance_id`.

## Producer services

Existing code compiles unchanged unless it calls `AccessLogEvent.Validate` or `EnsureTimestamp`, which were removed. Add the source and a shutdown call:

```go
logClient := accesslog.NewClient(accesslog.ClientConfig{
    IngestionURL: os.Getenv("HUB_INGESTION_URL"),
    ServiceName:  "billing-service",
    IngestAPIKey: os.Getenv("INGEST_API_KEY"),
    Source: accesslog.Source{
        Environment: os.Getenv("APP_ENV"),
        Deployment:  os.Getenv("DEPLOYMENT_MODE"), // "saas" or "onpremise"
        InstanceID:  os.Getenv("INSTANCE_ID"),
        Version:     version,
    },
})

// After the HTTP and gRPC servers have stopped:
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := logClient.Shutdown(ctx); err != nil {
    log.Warn().Err(err).Msg("activity logs not fully flushed")
}
```

## Behaviour changes

| Change | What to check |
|--------|---------------|
| `actor.client_key`, `actor.code_hospital`, and user details from request or response bodies are no longer sent | hub-logs-service derives them when reading. Anything that queries those ClickHouse columns directly sees them empty for new events |
| Required fields are no longer enforced on the way in | hub-logs-service reports them as `warnings` on the entry |
| An empty `actor` is omitted | Direct readers of the JSON |
| gRPC connection metadata (`:authority`, `content-type`, `te`, encoding headers, `grpc-timeout`, `traceparent`) is not recorded | Readers of `request_params.metadata` |
| Bodies are sent as the application wrote them, apart from redaction; key order is kept | Comparisons of stored JSON text |
| Non-object request bodies, such as arrays, are now recorded | Readers that expect an object |
| `timestamp` has milliseconds | Parsers that require whole seconds |
| Streaming `response_body` is the first message sent, not the last | Readers of streaming responses |
| Messages and bodies over 1 MiB are omitted | Raise `Capture.MaxCaptureBytes` if needed |
| Request bodies are limited to `MaxResponseBytes` | Set `Capture.MaxRequestBytes` for a different limit |
| Truncated bodies are `{"_truncated": true, "_raw": "..."}` | Consumers that expected a partial object |
| More keys are redacted; `-`, `_` and case are ignored | Dashboards that read one of these values |
| `ActorExtractor` also applies to HTTP; its non-empty fields win | Services that set it |
| HTTP reads `tenant-hub-id` / `x-tenant-hub-id` | Services that send these headers |
| UUIDs no longer become a number in `user_id` | Set `Actor.UUIDClaims` to record them as `user_uuid` |
| Delivery uses a queue (1000 events, 4 workers) with 3 retries | Call `Shutdown`; watch for "send queue full" |
| A retried event can arrive twice | Counts of events |
| Panicking handlers produce a 500 event | Error-rate alerts |

## Offline limits

The queue is held in memory. With the defaults, retries wait about 3.5 seconds in total. For on-premise sites sending to a central service, raise `MaxRetries` (8 waits about two minutes) and `QueueSize`, or implement `Sender` with durable storage. Events are still lost when the process stops during an outage.
