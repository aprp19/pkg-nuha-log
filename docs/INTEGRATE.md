# Add pkg-nuha-log to a service

- **Developers:** do [Part 1](#part-1--for-the-developer).
- **AI agents:** follow [Part 2](#part-2--for-the-agent) in the repository of the service being integrated.
- **Hub and CRM services:** use the prompt and exact code in [Part 3](#part-3--hub-and-crm-services).
- **HRIS services:** also read [HRIS.md](HRIS.md).

## Part 1 — for the developer

### Give your agent this prompt

Open your service's repository and paste:

```text
Integrate github.com/aprp19/pkg-nuha-log v0.5.0 into this service.
Run `go get github.com/aprp19/pkg-nuha-log@v0.5.0`, then read the file
docs/INTEGRATE.md inside the directory printed by
`go list -m -f '{{.Dir}}' github.com/aprp19/pkg-nuha-log`
and follow "Part 2 — for the agent" exactly. Do not commit.
Finish with the report that the file asks for.
```

### What you must do yourself

Before the agent starts:

- [ ] Confirm that the log pipeline (hub-logs-service, hub-consumer-service, hub-ingestion-service) stores the v0.4.0 fields. `actor.attributes` (v0.4.5) and log lines (v0.5.0) need newer versions still. Older services silently drop new fields.

Decide, and tell the agent if it asks:

- [ ] **Service name**, for example `billing-service`.
- [ ] **Login method.** Are there public routes, or cookie or API-key logins? If so, a forged token could set the logged user, and the agent must use the safer option.
- [ ] **Sensitive fields** specific to your service, such as national ID numbers or medical data. Passwords, tokens, secrets, cookies, OTPs and PINs are already hidden. Error messages and plain text are never scanned.
- [ ] **Caller IP and user agent.** These are personal data and are off unless you ask for them.
- [ ] **Log lines of each request** (v0.5.0). Off unless you ask for them, because log messages are **not** redacted.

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
- **Stop and ask** if: v0.5.0 cannot be downloaded; the service uses neither Echo v4 nor gRPC (Gin, Fiber and plain `net/http` are not supported); or you cannot tell whether routes are authenticated.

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
go get github.com/aprp19/pkg-nuha-log@v0.5.0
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
| Developer asked for log lines | `Logs: accesslog.LogsConfig{Enabled: true}`, and wrap the zerolog writer: [Log lines on each request](../accesslog/README.md#log-lines-on-each-request) |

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

## Part 3 — Hub and CRM services

Hub and CRM services come from the same template, so the steps are the same in each. Follow this part **with** Part 2: it says where each step goes. A project newly created with `setup-withlog.sh` already has all of it.

### Prompt for a hub or CRM service

```text
Integrate github.com/aprp19/pkg-nuha-log v0.5.0 into this service.
Run `go get github.com/aprp19/pkg-nuha-log@v0.5.0`, then download and read all of
https://raw.githubusercontent.com/aprp19/pkg-nuha-log/main/docs/INTEGRATE.md
(the copy inside the v0.5.0 module does not have Part 3 yet).
Follow "Part 2 — for the agent", using "Part 3 — Hub and CRM services"
for the exact files and code. Do not commit.
Finish with the report that the file asks for.
```

### Names to use

| Service | `ServiceName` | Module tag |
|---------|---------------|------------|
| crm-gateway-service | `crm-gateway-service` | `gateway` |
| crm-access-service | `crm-access-service` | `access` |
| crm-organization-service | `crm-organization-service` | `organization` |
| crm-client-service | `crm-client-service` | `client` |
| crm-implementation-service | `crm-implementation-service` | `implementation` |
| crm-ingestion-service | `crm-ingestion-service` | `ingestion` |
| crm-lead-service | `crm-lead-service` | `lead` |
| crm-notification-service | `crm-notification-service` | `notification` |
| crm-report-service | `crm-report-service` | `report` |

Any other service: the repository name, and the last word before `-service`. The Go module name can differ from the repository name (`access`, `organization`, `report`), so take import paths from `go.mod`.

### Which steps apply

| The service | Do |
|-------------|----|
| Has no accesslog yet | Steps 1 to 7 |
| Already has it on an older version | `go get` v0.5.0, then compare with every step. Often missing: the logger and `ErrorResponse` (step 5), the flush (step 4), and HTTP logging where only gRPC is wired |
| Is gRPC only (crm-lead-service) | Steps 1, 2, 3, 5 and 6, with the [differences below](#crm-lead-service) |

### Step 1 — `internal/config/config.go`

Add `AccessLog *AccessLogConfig` to `Config`, then:

```go
type AccessLogConfig struct {
	IngestionURL string
	IngestAPIKey string
	Deployment   string
	InstanceID   string
}
```

In `Load()`:

```go
AccessLog: &AccessLogConfig{
	IngestionURL: getEnvOrDefault("HUB_INGESTION_URL", ""),
	IngestAPIKey: getEnvOrDefault("INGEST_API_KEY", ""),
	Deployment:   getEnvOrDefault("DEPLOYMENT_MODE", ""),
	InstanceID:   getEnvOrDefault("INSTANCE_ID", ""),
},
```

Keep the defaults empty. If a real URL or key is already written there, replace it with `""` and tell the developer in the report: the variables must be set in every environment first, and the key must be changed.

### Step 2 — `internal/bootstrap/accesslog.go` (new file)

```go
package bootstrap

import (
	"strings"

	"notification/internal/config" // this service's module name

	"github.com/aprp19/pkg-nuha-log/accesslog"
)

// AccessLogModule tags every event of this service.
const AccessLogModule = "notification"

// InitAccessLog creates the activity log client. Call it once.
func InitAccessLog(cfg *config.Config) *accesslog.Client {
	return accesslog.NewClient(accesslog.ClientConfig{
		IngestionURL: cfg.AccessLog.IngestionURL,
		IngestAPIKey: cfg.AccessLog.IngestAPIKey,
		ServiceName:  "crm-notification-service",
		Source: accesslog.Source{
			Environment: cfg.HTTP.Env,
			Deployment:  cfg.AccessLog.Deployment,
			InstanceID:  cfg.AccessLog.InstanceID,
		},
		Actor: accesslog.ActorConfig{Priority: accesslog.ActorPriorityContext},
		Skip:  isLongLived,
	})
}

// isLongLived leaves WebSocket and SSE connections out of the log.
func isLongLived(r accesslog.RequestInfo) bool {
	return strings.EqualFold(r.Header("Upgrade"), "websocket") ||
		strings.Contains(r.Header("Accept"), "text/event-stream") ||
		strings.HasSuffix(r.Path, "/stream")
}
```

The template's login needs no other `Actor` settings: it uses the `Authorization` header, the `nuha_session` cookie and the `userID` and `email` context keys, which are all defaults. On public routes a token is not verified, so the logged user is only a hint there.

### Step 3 — `internal/bootstrap/grpc.go`

Take the client as a parameter. Replace `grpc.UnaryInterceptor(...)`:

```go
func InitGRPC(cfg *config.Config, logClient *accesslog.Client) (*grpc.Server, net.Listener, error) {
	// ...
	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			middleware.GRPCAuthInterceptor(cfg),
			logClient.UnaryServerInterceptor(AccessLogModule),
		),
		grpc.ChainStreamInterceptor(
			logClient.StreamServerInterceptor(AccessLogModule),
		),
	)
```

If the service has a stream auth interceptor, put it before the log interceptor.

### Step 4 — `internal/server/server.go`

Add `AccessLog *accesslog.Client` to `ServerManager`. In `NewServerManager`:

```go
logClient := bootstrap.InitAccessLog(cfg)
accessLog := logClient.GroupWrapper(bootstrap.AccessLogModule)

api := e.Group("/api/v1")
api.Use(accessLog)

protectedAPI := e.Group("/api/v1")
protectedAPI.Use(middleware.AuthMiddleware(cfg)) // auth first
protectedAPI.Use(accessLog)

// ...
grpcServer, grpcListener, err := bootstrap.InitGRPC(cfg, logClient)
```

This logs every route in both groups. Do **not** also wrap single routes with `wrap(...)`: each request would be logged twice. Keep the service's own group paths.

Set `AccessLog: logClient` in the returned `ServerManager`. At the end of `Shutdown`, after `s.GRPC.GracefulStop()`:

```go
flushCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
defer cancel()
if err := s.AccessLog.Shutdown(flushCtx); err != nil {
	logger.Warn().Err(err).Msg("Activity logs not fully flushed")
}
```

Older services ask `Are you sure you want to shutdown the server? (Y/N)` when they receive a stop signal. In a container nobody can answer, so the process is killed and the flush never runs. Do not change that yourself; name it in the report. The developer can copy `Run` from a project created with `setup-withlog.sh`.

### Step 5 — errors

`pkg/logger/logger.go`: import `nuhalog "github.com/aprp19/pkg-nuha-log/logger"` and change one line:

```go
Error = nuhalog.Error
```

`pkg/utils/utils.go`: first lines of `ErrorResponse`:

```go
if statusCode >= 500 {
	logger.Error().Str("reason", reason).Msg(message)
}
```

In gRPC handlers, log before returning `codes.Internal` or `codes.Unknown`, and only there. If the build fails on `Int32`, use `Int("key", int(value))`.

### Step 6 — calls to other services

Add the client interceptors to every `grpc.NewClient`. Common places: `DefaultClientDialOptions` in `pkg/grpc/auth.go`, `initAuthClient` in `internal/middleware/auth_middleware.go`, and `routes.go`.

```go
grpc.WithChainUnaryInterceptor(
	accesslog.UnaryClientInterceptor(),
	AuthClientInterceptor(), // keep the existing ones
),
grpc.WithChainStreamInterceptor(accesslog.StreamClientInterceptor()),
```

For HTTP, call `accesslog.InjectHTTPOutgoing(req)` for our own services only, not for third parties or presigned upload URLs.

### Step 7 — check

Do [Verify](#10-verify) and [Report](#11-report). Then the developer calls one endpoint through crm-gateway-service and finds the gateway and the service in the logs UI under the same `trace_id`.

### crm-lead-service

It has no HTTP server and starts in `internal/app/app.go`:

- `internal/config/config.go` uses struct tags. Add `HubIngestionURL string` with `env:"HUB_INGESTION_URL"`, and the other variables the same way. The environment is `cfg.ENV`.
- Leave out `Skip`. Create the client in `New`, keep it on `App`, and chain the interceptors in the `grpc.NewServer` call there.
- `main` can exit as soon as `Serve` returns, before `App.Shutdown` finishes. Flush in both places; calling `Shutdown` twice is safe:

  ```go
  // in App.Shutdown after GracefulStop, and in App.Run after Serve returns
  a.flushAccessLog()
  ```

  where `flushAccessLog` holds the 10-second `Shutdown` block from step 4.
