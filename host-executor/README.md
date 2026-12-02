# EduCraft360 Restricted Host Executor (Phase 1)

This is a separate Go module providing a local Unix-domain-socket validation service. Phase 1 is deliberately dry-run only: it validates a typed deployment request and returns a plan. It does not execute Docker, Compose, SQL, Nginx, TLS or shell operations and has no Docker socket dependency.

## API

All requests must arrive over the configured Unix socket and pass peer-credential policy. `HOST_EXECUTOR_PEER_POLICY=all` is the default: if both UID and GID lists are configured, both must match; `any` is an explicit alternative. On macOS the available peer credential does not include a trustworthy client GID, so any GID-restricted policy fails closed. Endpoints:

- `GET /v1/healthz` — authenticated read-only health response.
- `POST /v1/deployments/validate` — validates a JSON `DeploymentRequest` and returns `{valid:true,dry_run:true,plan:{...}}`.

The request must contain `request_id`, `idempotency_key`, `operation` (`validate_deployment` only), exact `educraft-school-<slug>` identity, immutable app/web image references, approved routing network, absolute paths beneath the configured deployment root, and bounded memory/CPU values. Unknown JSON fields, arbitrary commands, Compose YAML and Docker arguments are rejected. Reusing an idempotency key replays the original plan only for the same request identity. Per-project locks serialize validation.

## Configuration

Copy `.env.example` to a root-owned configuration location and replace every digest placeholder with a full 64-hex SHA-256 digest. Configuration is fail-closed: the socket, deployment root, audit path, peer policy, routing network, both image allowlists and resource limits are mandatory. The service identity should be a dedicated non-root account.

## Build and local test

```sh
go test ./...
go test -race ./...
go build ./cmd/executor
```

The example systemd unit is disabled by default and contains hardening appropriate for the foundation service. It does not mount Docker or grant privileged access.

The filesystem helper is a separate dry-run-safe binary (`cmd/fs-helper`). It accepts only signed `prepare_school_directory`, `write_managed_file` and bounded `rollback_school_directory` envelopes, runs as a dedicated unprivileged identity, uses a private Unix socket, and performs Linux `openat`/`mkdirat` operations with `O_NOFOLLOW`. It is not connected to Provisioner job claiming and has no Docker, database, Nginx or TLS access. See `fs-helper.env.example` and `systemd/educraft360-fs-helper.service.example`; point the root only at a disposable test directory.

The Stage 3 database helper is a separate binary (`cmd/db-helper`) and package (`internal/dbhelper`). It accepts only signed `provision_school_database` requests, derives identifiers from a validated slug, uses an allowlisted school-schema grant, never drops databases/users, and does not return generated passwords. `DB_HELPER_APPLY_ENABLED=false` is required by default; integration tests use a disposable MySQL 8 service and an injected test-only handoff sink. See `db-helper.env.example` and `systemd/educraft360-db-helper.service.example`.

## Stage 1 durable dry-run control plane

Stage 1 persists operation records under `HOST_EXECUTOR_STATE_PATH` (or a state file adjacent to the audit log), uses atomic replacement plus `flock`, keeps per-school lock files, hashes the canonical typed request, rejects conflicting idempotency reuse, and marks incomplete `received` records as recovered on restart. Admission is bounded by `HOST_EXECUTOR_MAX_REQUESTS_PER_MINUTE` and `HOST_EXECUTOR_MAX_CONCURRENT_OPERATIONS`.

`POST /v1/operations/validate` accepts a versioned HMAC-SHA256 operation envelope with a nonce, expiry, authorized operation, canonical plan hash and typed request. The signing key is owned only by the Host Executor trust boundary and must be injected through a root-readable secret mechanism; it is not a Central CMS or school credential. The legacy unsigned validation route remains compatibility-only and must be disabled before privileged helpers are introduced.

## Security boundary and future work

The executor independently validates project identity, digests, networks, resource limits, canonical paths, symlink-free parents and effective-UID ownership. Exact typed requests and fixed operation names prevent command injection. Audit records are append-only JSONL files with bounded identifiers; an audit write or sync failure fails the request closed. Socket startup refuses symlinks, regular files, unsafe directories and active listeners, and only removes a verified stale socket owned by the executor. Socket permissions are applied and verified as a fatal startup step.

These checks do not create a privileged execution boundary. A future execution component must be separately isolated, use a narrowly scoped host helper or daemon, revalidate an immutable staged plan immediately before execution, and provide OS-level controls for Docker, filesystem and network access. Docker socket access, database creation, Nginx reloads, certificate issuance and live deployment remain intentionally unimplemented.
