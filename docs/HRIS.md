# HRIS activity logging (agent playbook)

For AI agents adding or fixing activity logs in the HRIS services (`hris-gateway-service`, `hris-admin-service`, `hris-ess`, and similar). Read [INTEGRATE.md](INTEGRATE.md) first for the generic steps; this file only covers what is specific to HRIS.

**Rule: never change pkg-nuha-log for an HRIS need.** Everything below is configuration in the service's own repository. If something cannot be expressed with `ClientConfig`, stop and report it.

Requires **v0.4.5+** (`go get github.com/aprp19/pkg-nuha-log@v0.4.5`).

## How HRIS is shaped

- HRIS is **on-premise and multi-tenant**. One request belongs to one tenant, and tenants are identified by a UUID (`tenant_id`) and optionally a `tenant_hub_id`.
- The **gateway** receives mobile and web requests, verifies the signature, and stores the canonical tenant in the Echo context (`c.Set("tenant_id", ...)`). Clients send it in the `x-tenant-id` or `x-tenant-hub-id` headers, so the headers are **hints only**.
- **hris-ess** receives gRPC with metadata `x-tenant-id`, `tenant-name`, `token` (the HRIS JWT) and an encrypted `context` (database credentials).
- **hris-admin-service** often receives the tenant **inside the gRPC message** (`TenantId`), not in metadata.
- The HRIS JWT is **not** in `Authorization`. It is in the `token` header (HTTP) or `token` metadata key (gRPC). Claims: `iduser`, `nik_pegawai`, `kode_role`, `username`, `id_perusahaan`, `uid_perusahaan`, `nama_perusahaan`, `tipe_perusahaan`, `id_jabatan`, `session_channel`.
- The employee identity is the **NIK** (`nik_pegawai`, a string such as `06.01.25.0585`), not a numeric user ID.

## Actor model

Fixed fields: `user_id`, `user_email`, `user_name`, `user_uuid`, `tenant_hub_id`. Everything else goes into **`actor.attributes`** (flat string map). Do not invent new fixed fields.

| Fact | Where it goes | Source |
|------|---------------|--------|
| Tenant | `actor.tenant_hub_id` | verified context key, else `TenantResolver`, else header |
| User ID | `actor.user_id` | claim `iduser` (default list includes it) |
| Username | `actor.user_name` | claim `username` (default list includes it) |
| NIK | `attributes.nik` | claim `nik_pegawai` |
| Role | `attributes.role` | claim `kode_role` |
| Company | `attributes.company_name`, `attributes.company_uid`, `attributes.company_id`, `attributes.company_type` | claims `nama_perusahaan`, `uid_perusahaan`, `id_perusahaan`, `tipe_perusahaan` |
| Position | `attributes.position_id` | claim `id_jabatan` |
| Session channel | `attributes.channel` | claim `session_channel` |

The package decodes the token payload **without verifying it, for logging only**. Authentication stays in the service's own middleware. Never use these values for authorization.

## Shared config

Put this in the service's activity-log constructor, next to `Source` (`Deployment: "onpremise"`, `InstanceID` = the hospital or site name). Keep the existing `RedactKeys` and `Skip`.

```go
Actor: accesslog.ActorConfig{
    TokenHeaders: []string{"token", "Authorization"},
    Attributes: map[string]accesslog.AttributeSource{
        "nik":            {Claims: []string{"nik_pegawai"}},
        "role":           {Claims: []string{"kode_role"}},
        "company_name":   {Claims: []string{"nama_perusahaan"}},
        "company_uid":    {Claims: []string{"uid_perusahaan"}},
        "company_id":     {Claims: []string{"id_perusahaan"}},
        "company_type":   {Claims: []string{"tipe_perusahaan"}},
        "position_id":    {Claims: []string{"id_jabatan"}},
        "channel":        {Claims: []string{"session_channel"}},
    },
},
MaxRetries: 8, // on-premise sites reach the central ingestion service over slower links
```

Add `Capture: accesslog.CaptureConfig{DisableMetadata: true}` to any gRPC server that receives `key`, `gateway-key`, `x-key` or the encrypted `context` metadata, and redact `context`, `gateway_key`, `x_key`, `x_internal_key`, `admin_key`.

## Per service

### hris-gateway-service (Echo)

1. Add `ContextKeys: accesslog.ContextKeys{Tenant: "tenant_id"}` to `Actor`. The signature middleware sets it, so the logged tenant is the verified one.
2. The service registers the wrapper as global middleware (`e.Use(logClient.GroupWrapper("gateway"))`). From v0.4.5 the `handler` field is the route's own function name, and `"GET /route/:pattern"` for anonymous closures. Nothing to change in the service.
3. Keep `UnaryClientInterceptor()` and `StreamClientInterceptor()` on every outbound gRPC dial. For HTTP calls to a tenant's backend, call `accesslog.InjectHTTPOutgoing(req)` so one trace spans the hops.

### hris-admin-service (gRPC + REST)

1. gRPC messages carry the tenant. Add a resolver:

   ```go
   TenantResolver: func(r accesslog.RequestInfo) string {
       if m, ok := r.Request.(interface{ GetTenantId() string }); ok {
           return m.GetTenantId()
       }
       return r.Header("x-tenant-id")
   },
   ```

2. Register `UnaryServerInterceptor("admin")` **after** the service-key auth interceptor.

### hris-ess (gRPC, not yet integrated)

1. `go get` v0.4.5 and run `go mod tidy`.
2. Build the client as in the shared config. Tenant arrives in the `x-tenant-id` metadata key, which is a default tenant header, so no resolver is needed.
3. Register `logClient.UnaryServerInterceptor("ess")` **inside** the existing auth interceptor (`ChainUnaryInterceptor(authInterceptor, logInterceptor)`).
4. Route `Error` logging through `github.com/aprp19/pkg-nuha-log/logger` (see AGENTS.md "Producer logger wiring").
5. Calls with `is_system: true` skip token checks, so they have no user. That is expected.
6. Call `logClient.Shutdown(ctx)` after the server stops.

## Other applications

Never add a field to the package for a new application. Declare `Attributes` with the claim, context key or header that holds the value; use `AttributeResolver` when only code can derive it. The backend (hub-logs-service) and `fe-hub-logs` show whatever names arrive in `actor.attributes`.

## Filtering in fe-hub-logs

Every attribute above can be filtered in the log list (`attr=company_name:RS Radjak Purwakarta`). The UI offers a dropdown of the values seen in the selected window for attributes with at most 50 distinct values (`company_name`, `role`, `company_type`, `channel`). High-cardinality attributes such as `nik` use the "Other attribute" box (`nik:06.01.25.0585`). Nothing HRIS-specific is hard-coded in the pipeline.

## Pipeline prerequisite

hub-consumer-service must persist `actor.attributes` and `actor.tenant_hub_id`; hub-logs-service must return them; fe-hub-logs must display and filter on them (for example `Map(String,String)` in ClickHouse). Until then the producer is correct but the values are dropped silently.

## Verification

- [ ] `go build ./...` and the service's tests pass.
- [ ] An authenticated request produces an event with `actor.user_id`, `actor.tenant_hub_id` and `actor.attributes.nik`.
- [ ] Sending a different `x-tenant-id` header than the verified tenant does **not** change `tenant_hub_id` (gateway only).
- [ ] `handler` shows a real name or `METHOD /route`, never `func1`.
- [ ] No token, key or `context` value appears in the stored event.
- [ ] Nothing was committed.

Report: files changed, which attributes you mapped, and any HRIS service that could not be verified.
