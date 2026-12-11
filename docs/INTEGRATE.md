# Add pkg-nuha-log to a service

- **Developers:** do [Part 1](#part-1--for-the-developer).
- **AI agents:** follow [Part 2](#part-2--for-the-agent) in the repository of the service being integrated.

## Part 1 — for the developer

### Give your agent this prompt

Open your service's repository and paste:

```text
Integrate github.com/aprp19/pkg-nuha-log v0.4.5 into this service.
Run `go get github.com/aprp19/pkg-nuha-log@v0.4.5`, then read the file
docs/INTEGRATE.md inside the directory printed by
`go list -m -f '{{.Dir}}' github.com/aprp19/pkg-nuha-log`
and follow "Part 2 — for the agent" exactly. Do not commit.
Finish with the report that the file asks for.
```

### What you must do yourself

Before the agent starts:

- [ ] Confirm the log pipeline is on v0.4.0 or later (v0.4.5 adds `actor.attributes`: store it too) (hub-logs-service, hub-consumer-service, hub-ingestion-service). Older services silently drop the new fields.

Decide, and tell the agent if it asks:

- [ ] **Service name**, for example `billing-service`.
- [ ] **Login method.** Are there public routes, or cookie or API-key logins? If so, a forged token could set the logged user, and the agent must use the safer option.
- [ ] **Sensitive fields** specific to your service, such as national ID numbers or medical data. Passwords, tokens, secrets, cookies, OTPs and PINs are already hidden. Error messages and plain text are never scanned.
- [ ] **Caller IP and user agent.** These are personal data and are off unless you ask for them.

Set these values in every environment (`.env`, Docker Compose, Kubernetes, CI). Never commit the key.

| Variable | Example | Notes |
|----------|---------|-------|
| `HUB_INGESTION_URL` | `http://hub-ingestion-service:8080` | Base URL, without `/api/logs`. Empty means logs are discarded |
| `INGEST_API_KEY` | from your secret store | Must match hub-ingestion-service |
| `APP_ENV` | `production` | Often already set |
| `DEPLOYMENT_MODE` | `saas` or `onpremise` | |
| `INSTANCE_ID` | `site-001` | Unique for each installation |
| `APP_VERSION` | `1.4.0` | Usually set by the build |

After the agent finishes:

- [ ] Read the diff, especially route wrapping, interceptor order and shutdown.
- [ ] Make sure the service can reach `HUB_INGESTION_URL`, including firewalls at on-premise sites.
- [ ] Deploy, call one successful and one failing endpoint, and find both in the logs UI. Check the source section, the user, and that no secret is visible.

## Part 2 — for the agent

You are changing **one service**, not pkg-nuha-log. Make the smallest change that follows the service's existing structure and naming.

### Rules

- Do not edit the library, add a `replace` directive, or copy library code.
- Do not commit, push, or write real secrets or URLs into tracked files.
- Do not change authentication or business logic.
- Do not send logs to Redpanda or write your own sender.
- **Stop and ask** if: v0.4.5 cannot be downloaded; the service uses neither Echo v4 nor gRPC (Gin, Fiber and plain `net/http` are not supported); or you cannot tell whether routes are authenticated.

### 1. Inspect first

Find and note:

| Look for | Why |
|----------|-----|
| Go version in `go.mod` | Must be 1.25 or later; ask before raising it |
| `echo.New()` and route registration | HTTP integration |
| `grpc.NewServer` | Server interceptors |
| `grpc.NewClient`, `grpc.Dial` | Trace propagation |
| `http.NewRequest` calls to other services | Trace propagation |
| Auth middleware and interceptors: which context keys and token headers they use | Actor settings |
| Config loading and shutdown code | Where to create and close the client |
| `pkg/logger`, `ErrorResponse` | Error capture |
| An existing accesslog setup | Upgrade it; never wrap twice |

### 2. Install

```bash
go get github.com/aprp19/pkg-nuha-log@v0.4.5
```

Upgrading from an older version: `AccessLogEvent.Validate` and `EnsureTimestamp` no longer exist. Remove calls to them.

### 3. Create one client

Add the settings to the service's config in its usual style, and add the variables from Part 1 to `.env.example` or its equivalent with empty or sample values.

```go
import "github.com/aprp19/pkg-nuha-log/accesslog"

func NewAccessLog() *accesslog.Client {
	return accesslog.NewClient(accesslog.ClientConfig{
		IngestionURL: os.Getenv("HUB_INGESTION_URL"),
		ServiceName:  "billing-service",
		IngestAPIKey: os.Getenv("INGEST_API_KEY"),
		Source: accesslog.Source{
			Environment: os.Getenv("APP_ENV"),
			Deployment:  os.Getenv("DEPLOYMENT_MODE"),
			InstanceID:  os.Getenv("INSTANCE_ID"),
			Version:     os.Getenv("APP_VERSION"),
		},
	})
}
```

Create it once at startup and pass it to the router and gRPC setup.

### 4. Match the service's authentication

The defaults read `Authorization: Bearer`, the cookies `nuha_session` and `session`, the claims `userID`, `email` and `name`, and the context keys `userID`, `email`, `name` and `claims`. Add only the settings that differ.

| Situation | Add to `ClientConfig` |
|-----------|-----------------------|
| Public routes, or cookie or API-key login | `Actor: accesslog.ActorConfig{Priority: accesslog.ActorPriorityContext}` |
| Other context keys | `Actor.ContextKeys` |
| Other token header or cookie | `Actor.TokenHeaders`, `Actor.CookieNames` |
| Other claim names | `Actor.UserIDClaims`, `Actor.EmailClaims`, `Actor.NameClaims` |
| UUID or string user IDs | `Actor.UUIDClaims: []string{"sub"}` |
| Tenant in a claim, or derived by code | `Actor.TenantClaims`, or `TenantResolver` |
| Tokens must be verified before use | `Actor.ClaimsParser` |
| Service-specific sensitive fields | `RedactKeys: []string{"nik"}` |
| Health or metrics routes are wrapped | `Skip: func(r accesslog.RequestInfo) bool { return r.Path == "/health" }` |
| Developer asked for caller IP | `Capture: accesslog.CaptureConfig{ClientInfo: true}` |
| On-premise site sending to a central service | `MaxRetries: 8` |

### 5. HTTP (Echo)

Wrap handlers at route registration, one module name per feature:

```go
wrap := logClient.GroupWrapper("invoice")

protected := api.Group("", authMiddleware) // sets the user first
protected.GET("/invoices/:id", wrap(ctrl.GetByID))
protected.POST("/invoices", wrap(ctrl.Create))
```

- Wrap every business route. Skip health checks and static files.
- Pass the handler method itself, so the logged handler name is useful.
- A request rejected by middleware never reaches the wrapper and is not logged. Do not move auth to change this.
- If a global `HTTPErrorHandler` writes error JSON, call `accesslog.SetErrorResponse(c, payload)` there.

### 6. gRPC server

Auth comes first, activity log second:

```go
grpcServer := grpc.NewServer(
	grpc.ChainUnaryInterceptor(
		authUnaryInterceptor,
		logClient.UnaryServerInterceptor("invoice"),
	),
	grpc.ChainStreamInterceptor(
		authStreamInterceptor, // only if the service has one
		logClient.StreamServerInterceptor("invoice"),
	),
)
```

### 7. Outbound calls

Every gRPC connection to another service:

```go
conn, err := grpc.NewClient(address,
	grpc.WithTransportCredentials(creds), // keep the existing credentials
	grpc.WithChainUnaryInterceptor(accesslog.UnaryClientInterceptor()),
	grpc.WithChainStreamInterceptor(accesslog.StreamClientInterceptor()),
)
```

Every HTTP request to another service, using the incoming request's context:

```go
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err != nil {
	return err
}
accesslog.InjectHTTPOutgoing(req)
```

### 8. Capture error details

Point the service's error logger at the library. Other levels stay as they are.

```go
import nuhalog "github.com/aprp19/pkg-nuha-log/logger"

var Error = nuhalog.Error
```

It supports `Str`, `Strs`, `Int`, `Int64`, `Uint`, `Float64`, `Bool`, `Dur`, `Err`, `Any`, `Interface`, `Msg`, `Msgf` and `Send`. If the build fails on another method, use one of these.

- Log **server failures only**: HTTP 500 and above, gRPC `Internal` or `Unknown`. If there is a shared error response helper, do it there:

  ```go
  if statusCode >= http.StatusInternalServerError {
  	logger.Error().Str("reason", reason).Msg(message)
  }
  ```

- Do not log expected 4xx errors with `Error`.
- Capture works only on the request's own goroutine. In other goroutines use `accesslog.SetErrorContextContext(ctx, key, value)`.

### 9. Flush on shutdown

After the HTTP and gRPC servers have stopped:

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := logClient.Shutdown(ctx); err != nil {
	logger.Warn().Err(err).Msg("activity logs not fully flushed")
}
```

Check that this line is actually reached: `log.Fatal` or `os.Exit` before it skips the flush.

### 10. Verify

```bash
go mod tidy && go build ./... && go vet ./... && go test ./...
```

Add this test next to the client setup. It needs no ingestion service.

```go
type captured struct{ events chan accesslog.AccessLogEvent }

func (c captured) Send(_ context.Context, e accesslog.AccessLogEvent) error {
	c.events <- e
	return nil
}

func TestAccessLogRedacts(t *testing.T) {
	sink := captured{events: make(chan accesslog.AccessLogEvent, 1)}
	client := accesslog.NewClient(accesslog.ClientConfig{ServiceName: "test", Sender: sink})

	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"password":"hunter2"}`))
	handler := client.Wrap("test", func(c echo.Context) error { return c.NoContent(http.StatusOK) })
	if err := handler(echo.New().NewContext(req, httptest.NewRecorder())); err != nil {
		t.Fatal(err)
	}
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	data, err := json.Marshal(<-sink.events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Fatalf("secret was not redacted: %s", data)
	}
}
```

If the service has its own `RedactKeys`, build the client in the test with the same list and add one of those fields to the request body. For a gRPC-only service, skip this test unless Echo is already a dependency.

Then check:

- [ ] Exactly one client is created.
- [ ] Every business route and gRPC server has logging, and none is wrapped twice.
- [ ] Auth runs before logging.
- [ ] Every outbound call propagates the trace.
- [ ] No secret or real URL is in the diff.

### 11. Report

End with:

1. Files changed, one line each.
2. Routes and gRPC services covered, and any left out with the reason.
3. Actor settings chosen and why.
4. Results of build, vet and tests, with the output of any failure.
5. What the developer must still do: the unchecked items in Part 1, with this service's variable names and the files where they are set.
6. Anything you could not verify.
