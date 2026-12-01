# EduCraft360 School Provisioner

This is a separate Go service for processing Central provisioning jobs. It is intentionally safe by default.

## Current implementation

- HMAC-SHA256 Central client using the exact Central canonical request format.
- Job claim, lease heartbeat, checkpoint, completion and failure methods.
- Strict slug, HTTPS-domain, target and immutable-image validation.
- Idempotent deployment-plan generation.
- Dry-run mode that does not contact Central and cannot claim or advance jobs.
- Explicit interfaces for infrastructure execution.
- `jobs.Orchestrator`, which composes the adapters, renews the Central lease during each stage, preserves managed `.env` credentials on retries, and records checkpoints.
- Secure filesystem and MySQL adapter implementations plus narrow Docker, proxy, certificate and health interfaces in `internal/infra`.

Apply mode is still disabled unless `PROVISIONER_APPLY_ENABLED=true`, and the command refuses to start apply mode until the complete host adapter composition is wired and reviewed. The orchestrator is injectable for disposable integration tests; no production resource is modified by this service.

## Configuration

```env
CENTRAL_API_URL=https://central.educraft360.com/api
PROVISIONER_ID=provisioner-primary
PROVISIONER_SECRET=sample-secret
PROVISIONER_DRY_RUN=true
PROVISIONER_APPLY_ENABLED=false
PROVISIONER_DEPLOYMENT_ROOT=./provisioner-work
PROVISIONER_ALLOWED_DOMAINS=educraft360.com
```

`PROVISIONER_SECRET` must match the named secret configured in Central's `PROVISIONER_SECRETS`. The client signs the actual escaped request path, including any `/api` prefix present in the configured URL.

## Dry-run plan validation

Dry-run mode never claims jobs. To validate a non-production claim-shaped JSON file:

```sh
go run ./cmd/provisioner --plan-file ./job.json
```

The plan contains the intended directory, Compose project, database identifiers and operation list. It does not create files, databases, containers, certificates or proxy configuration.

## Future apply adapters

The planned adapters must implement the `provision.Executor` interface and be independently tested behind mocks for Docker Compose, MySQL, filesystem, Nginx, certificates and health checks. They must use allowlisted paths/images, no shell interpolation, durable checkpoints and rollback that never deletes persistent school data automatically.
