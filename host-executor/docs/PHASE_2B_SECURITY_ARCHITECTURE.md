# EduCraft360 Phase 2B.1 — Restricted Automated Provisioning Architecture

Status: design only. This document does not authorize apply mode, Docker access, production changes or installation of privileged helpers.

## Security objective and invariants

The goal is to provision one isolated school deployment on the existing Hostinger Ubuntu VPS without giving Central CMS, the Provisioner container or a general-purpose process host-level authority. The following invariants are mandatory:

- Central CMS can request and observe a leased job, but cannot issue host commands, Compose YAML, SQL, Nginx syntax or certificate-key material.
- The Provisioner can validate a Central job and ask the Host Executor to validate a typed plan. It cannot access the Docker socket, MySQL administration credentials, host Nginx files or private keys.
- The Host Executor remains a policy enforcement point. It accepts only fixed typed operations, independently validates every field, and does not execute arbitrary commands.
- A future privileged operation helper is a separate trust boundary. It receives a canonical, signed plan—not user input—and exposes only one narrowly scoped operation at a time.
- Every school uses `educraft-school-<slug>` as its Compose project name. No school container may join `educraft-docker_app-network`.
- The only shared routing network permitted for schools is the explicitly configured `educraft360-school-routing`; only each school web container joins it.
- `PROVISIONER_DRY_RUN=true` and `PROVISIONER_APPLY_ENABLED=false` remain the default and required state until all acceptance gates pass.

## Trust boundaries

```text
                         Central control plane
       +------------------------------------------------------+
       | Central CMS/API: jobs, leases, plans, subscriptions  |
       +--------------------------+---------------------------+
                                  | HTTPS + HMAC + lease
                                  v
       +------------------------------------------------------+
       | Provisioner container (non-root, no host mounts)     |
       | local plan validation, Central heartbeat, audit      |
       +--------------------------+---------------------------+
                                  | Unix socket, peer UID/GID
                                  | fixed validate_deployment schema
                                  v
       +------------------------------------------------------+
       | Host Executor (dedicated non-root systemd service)   |
       | independent policy, canonical paths, idempotency     |
       +--------------------------+---------------------------+
                                  | signed canonical operation only
                 +----------------+----------------+
                 v                                 v
       +----------------------+          +----------------------+
       | Restricted helpers   |          | Read-only inspectors  |
       | fs / mysql / docker  |          | health / audit       |
       | nginx / tls          |          | no mutation           |
       +----------+-----------+          +----------------------+
                  | narrowly scoped OS APIs
                  v
       Existing VPS resources: Docker, MySQL, educraft_nginx, Certbot/TLS
```

Trust boundaries are process boundaries, not merely Go interfaces. Central-originated strings are untrusted at every boundary. A helper must not trust validation performed by its caller; it repeats authorization, identity, path and resource checks immediately before mutation.

## Existing implementation and inconsistencies

Implemented today:

1. Central issues leased provisioning jobs and the Provisioner has HMAC/replay-protected Central calls.
2. `DeploymentSpec` and the Compose adapter enforce immutable digest-shaped images, the `educraft-school-` namespace, derived private network/web alias, safe path rules, exact trusted Compose bytes and healthy app/web checks.
3. The Host Executor Phase 1 accepts only `validate_deployment` over an authenticated Unix socket, has UID/GID policy, bounded resources, idempotency and dry-run plans.
4. Phase 2A `HostExecutorClient` locally validates a spec, maps only the typed request, uses a Unix socket and strictly verifies the returned plan.
5. Nginx is designed to write only per-school files under the dedicated school include directory; `default.conf` and the loader are not targets.

Gaps that block apply mode:

- Host Executor has no privileged operation implementation and no signed-plan handoff to helpers.
- The Provisioner client is intentionally not wired into the worker or live job-claiming path.
- No restricted MySQL, Docker, filesystem, Nginx or TLS helper exists or has been authorized.
- Existing Compose validation uses `docker compose` in the Provisioner adapter design, but the production Provisioner container has no Docker socket; the future Docker helper must own this capability instead.
- The documented shared MySQL/Redis topology and Nginx bind mounts require read-only VPS discovery before values are configured; this design does not assume undocumented paths.
- Certificate issuance and renewal ownership is not yet fixed. No private key may cross Central, the Provisioner socket or ordinary audit logs.
- The current in-memory idempotency and locks are process-local. Apply mode requires durable operation records and cross-process locking.

Stage 1 implementation decisions: the dry-run executor now persists JSON operation records through atomic replacement and an `flock`-protected state file, with per-school lock files, plan hashes, replay/conflict detection and restart recovery of `received` records. A bounded in-process admission limiter protects the validation service; it is not a substitute for host-level quotas. Signed envelopes use HMAC-SHA256 over a canonical JSON envelope and a configured Host Executor signing key. That key belongs only to the Host Executor trust boundary and must be provisioned through a root-readable secret mechanism; it is not a Central or school secret. The existing unsigned Phase 2A validation endpoint remains for compatibility, while the signed `/v1/operations/validate` endpoint is the Stage 1 contract; apply-mode callers must use signed envelopes.

Security limitation: the legacy `/v1/deployments/validate` endpoint is still available for the existing Phase 2A client and is protected by Unix peer authorization but not an operation signature. It must be removed or placed behind an explicit compatibility flag before any privileged helper or apply mode is enabled.

State files are now accepted only below an owned, non-group-writable directory; existing state must be a regular mode-0600 file and its lock is protected by `flock`. Corrupt/truncated JSON is a hard failure and is never replaced, preserving the evidence and preventing loss of replay history. Atomic rename is followed by a directory sync, but a hostile root filesystem or kernel-level race remains outside the service boundary.

Envelope signatures use a domain-separated HMAC input (`educraft360-host-executor/v1/operation-envelope`) and an explicit signing-key ID. Rotation requires deploying a new key ID/configuration, draining/rejecting old envelopes, and retaining no old key in logs or state; overlapping key acceptance is not enabled by default. Signature comparison uses `hmac.Equal`.

## Fixed operation API

The Host Executor's public socket API remains small. Unknown JSON fields, trailing JSON, oversized bodies and arbitrary command fields are rejected.

### Read-only endpoints

`GET /v1/healthz`

Authenticated by Unix peer UID/GID. Returns `{ "status": "ok", "dry_run": true }`. It never claims a Central job or inspects production credentials.

`POST /v1/deployments/validate`

The existing Phase 2A request is the only operation enabled in the current service:

```json
{
  "request_id": "prov-job-123",
  "idempotency_key": "school-uuid-attempt-1",
  "operation": "validate_deployment",
  "project_name": "educraft-school-alpha",
  "deployment_slug": "alpha",
  "app_image": "registry/app@sha256:<64 lowercase hex>",
  "web_image": "registry/web@sha256:<64 lowercase hex>",
  "routing_network": "educraft360-school-routing",
  "deployment_root": "/srv/educraft360/schools",
  "deployment_dir": "/srv/educraft360/schools/alpha",
  "compose_path": "/srv/educraft360/schools/alpha/compose.yml",
  "storage_path": "/srv/educraft360/schools/alpha/storage",
  "bootstrap_path": "/srv/educraft360/schools/alpha/bootstrap-cache",
  "memory_mb": 512,
  "cpus": 1
}
```

The response must be the exact typed shape emitted by the Host Executor, with no unknown fields:

```json
{
  "request_id": "prov-job-123",
  "valid": true,
  "dry_run": true,
  "plan": {
    "request_id": "prov-job-123",
    "idempotency_key": "school-uuid-attempt-1",
    "project_name": "educraft-school-alpha",
    "private_network": "educraft-school-alpha_private",
    "web_alias": "educraft-school-alpha-web",
    "deployment_dir": "/srv/educraft360/schools/alpha",
    "compose_path": "/srv/educraft360/schools/alpha/compose.yml",
    "app_image": "registry/app@sha256:<digest>",
    "web_image": "registry/web@sha256:<digest>",
    "routing_network": "educraft360-school-routing",
    "memory_mb": 512,
    "cpus": 1,
    "dry_run": true,
    "validated_at": "2026-12-02T00:00:00Z"
  }
}
```

Future mutation endpoints must not be added as generic `execute` or `command` endpoints. Each operation must have its own route, request type, authorization rule, idempotency scope and compensating rollback. The proposed operation names are:

- `prepare_school_directory` — create only the approved school directory and fixed subdirectories.
- `provision_school_database` — create one database/user with a restricted helper account.
- `stage_school_compose` — write only the canonical generated Compose file and managed `.env` atomically.
- `start_school_containers` — start the prevalidated Compose project, never arbitrary CLI arguments.
- `activate_school_proxy` — stage one `<slug>.conf`, syntax-test, reload shared Nginx, and rollback on failure.
- `ensure_school_certificate` — issue/renew only the requested validated domain through the TLS helper.
- `inspect_school_health` — read-only exact service and HTTPS health verification.

No delete operation should be exposed to Central. Deprovisioning requires an operator-approved, separately audited workflow with retention and backup checks. Helpers must reject a request whose target identity, idempotency key, canonical plan hash or lease authorization does not match their own record.

## Deployment restrictions

### Identity and naming

- Project: `educraft-school-<slug>`, slug lowercase `[a-z0-9-]`, 2–48 characters, no leading/trailing hyphen.
- Private network: `<project>_private`, internal and school-specific.
- Web alias: `<project>-web`.
- Routing network: exactly the configured `educraft360-school-routing`; reject `educraft-docker_app-network` unconditionally.
- No service may publish a host port. The web service alone joins the private and routing networks; the app service joins only the private network.

### Images and Compose

- App and web images must be exact entries in separate allowlists and referenced by full immutable SHA-256 digest.
- Empty or extra allowlist entries fail closed at the execution boundary.
- Compose is generated from a trusted template. Central cannot provide Compose YAML, shell, Docker flags, mounts, capabilities, privileged mode, host networking or Docker socket paths.
- The Docker helper must parse/validate a typed deployment plan independently; `docker compose config` is an additional check, never the security boundary.

### Filesystem

- Root is an operator-created absolute directory owned by the executor/helper account or a dedicated controlled group.
- Canonicalize every existing path component and reject symlinks, traversal, unexpected file types and paths outside the root.
- Compose, `.env`, storage and bootstrap paths are fixed children of the school directory. Use atomic `openat`/rename-style operations in a helper that holds a directory file descriptor where possible.
- Never recursively delete a root, school directory, database data directory or Nginx shared configuration.

### Resource policy

The initial policy must be explicit and versioned: memory and CPU ceilings, read-only root filesystems where compatible, `no-new-privileges`, no added capabilities, fixed health checks, restart policy and no published ports. Changes require policy review and a new plan hash; Central cannot raise limits per request.

## Least-privilege helper architecture

The Host Executor should not receive the Docker socket or database root password. Prefer separate root-owned systemd helpers, each with a private Unix socket and a distinct service identity:

| Helper | Capability | Must not have |
|---|---|---|
| `educraft-fs-helper` | Create/write fixed school directories under the deployment root; atomic files; ownership/modes | Docker, SQL, Nginx, TLS keys, arbitrary paths |
| `educraft-db-helper` | Connect through a local restricted MySQL account; create one database/user and grants for a validated school identifier | MySQL root password, other databases, `DROP`, global grants, schema migrations |
| `educraft-docker-helper` | Access Docker API/socket and operate only on an approved project/network/image plan | General Docker CLI, host mounts, privileged containers, arbitrary networks, delete-all operations |
| `educraft-nginx-helper` | Stage one school include, run syntax test and reload existing `educraft_nginx` | `default.conf`, loader replacement, container recreation, arbitrary Nginx files |
| `educraft-tls-helper` | ACME issue/renew for validated domain; write certificate/key to dedicated root-owned paths | Central secrets, arbitrary domains, key export, private-key logging |
| `educraft-health-helper` | Read-only container/proxy checks | Mutations, Docker socket write operations |

Each helper validates the same canonical plan hash and operation nonce. The Host Executor authorizes the helper request; the helper independently checks its local allowlist and target ownership. A helper crash or timeout is a failed operation, not success.

## MySQL design

Use a separate restricted provisioning identity created by an operator, stored in a root-readable secret file accessible only to `educraft-db-helper`. Do not reuse the existing application, Central CMS or production administrative credentials. The identity should have only the minimum server privileges needed to create a database and user with a validated prefix, for example:

```text
Database: educraft_<slug>
User:     school_<slug>
```

The helper must use parameterized/validated identifiers (identifiers cannot be SQL parameters), enforce maximum lengths, reject existing ownership mismatches, grant only that database, and never grant `GRANT OPTION`, global privileges, file access or administration. Passwords are generated inside the helper, returned once through an authenticated local response, written only to the school `.env` with restrictive mode, and excluded from Central events, plans and audit details. Migrations and seeders remain an installer responsibility until separately designed.

## Nginx and TLS design

The shared Nginx container remains running. The Nginx helper writes only the host-side dedicated school configuration directory corresponding to `/etc/nginx/school-conf.d`; it never replaces `/home/galexp/nginx_config/default.conf` or the loader `/etc/nginx/conf.d/educraft360-schools.conf`. Activation sequence:

1. Validate domain ownership against the Central-approved domain and school identity.
2. Ensure certificate paths are provisioned by the TLS helper; keys are root-owned and not readable by the Provisioner.
3. Stage `<slug>.conf` in the dedicated directory with restrictive mode.
4. Run Nginx syntax validation against the live container configuration.
5. Atomically activate the file and reload the existing Nginx process/container without recreation.
6. Verify HTTPS reaches the exact `<project>-web` alias.
7. On any failure, restore the previous per-school file, revalidate and reload; never leave a half-activated route.

TLS issuance should use HTTP-01 only if the existing proxy/challenge path is verified; otherwise use DNS-01 through a narrowly scoped DNS provider credential. Renewal must be timer-driven by the TLS helper, validate the resulting certificate/domain, atomically replace key/cert files, and reload Nginx only after syntax validation. Private keys remain on the VPS, mode `0600`, owned by the TLS/Nginx-consumer identity, and are never included in plans or logs.

## Idempotency, concurrency, audit and recovery

- Central job ID, request ID and idempotency key are distinct. The idempotency key is scoped to `(school, operation, plan_hash)` and replaying it with different content fails closed.
- Persist operation records before mutation: requested, authorized, staged, applied, verified, rolled_back, failed. Store hashes and metadata, never secrets.
- Hold a per-school lock in the Host Executor and a cross-process lock in each helper. Do not rely only on in-memory Go mutexes.
- Heartbeat/lease loss cancels future operations. A helper must check the lease/operation nonce before each mutation.
- Audit logs are append-only, synchronized, permission-restricted and monitored. Audit failure is a fail-closed operation failure.
- Rollback is compensating, explicit and bounded. Never automatically delete persistent databases or school data after a partial failure.
- Recovery uses the last known-good Compose/config/certificate versions, verifies hashes, then performs a controlled health check. Operator escalation is required if rollback validation fails.

## Permissions matrix

| Actor/identity | Central API | Provisioner socket | Host Executor socket | FS helper | DB helper | Docker helper | Nginx/TLS helpers |
|---|---:|---:|---:|---:|---:|---:|---:|
| Central CMS | job/lease API only | no | no | no | no | no | no |
| Provisioner container | HMAC HTTPS | client only | validate-only | no | no | no | no |
| Host Executor service | no Central secret by default | server peer auth | owns policy | client only | client only | client only | client only |
| FS helper | no | no | narrow operation | deployment root only | no | no | no |
| DB helper | no | no | narrow operation | `.env` handoff only | restricted MySQL account | no | no |
| Docker helper | no | no | narrow operation | approved Compose dir read | no | Docker API only | no |
| Nginx helper | no | no | narrow operation | school include dir only | no | read-only inspect | Nginx test/reload only |
| TLS helper | no | no | narrow operation | certificate/key dirs only | no | no | ACME/DNS scope only |
| `educraft_nginx` | no | no | no | mounted config/cert reads | no | existing container | reload signal only |
| Operator | audited administration | controlled deployment | controlled service | emergency recovery | credential rotation | daemon administration | certificate recovery |

All services run non-root where possible. Any helper requiring root/Docker group membership is isolated in its own systemd unit, has no public TCP listener, uses `NoNewPrivileges` where compatible, restricts filesystem/network/address families, and has a separate audit identity. The Provisioner container must never be placed in the Docker group.

## Threat model

| Threat | Control | Residual risk/requirement |
|---|---|---|
| Compromised Central account submits malicious job | HMAC/lease, exact schemas, independent validation, image/domain allowlists | Central compromise can request approved operations; operator approval and rate limits remain needed |
| Request replay | Central nonce/lease plus local request/idempotency records and operation nonce | Durable state and clock monitoring required |
| Provisioner container compromise | no Docker socket, no host mounts, Unix peer policy, fixed client schema | Compromise can call only the permitted local socket identity; socket group membership must be minimal |
| Host Executor compromise | separate helpers, no direct broad privileges, signed plan hashes | Root/helper compromise remains a host incident; systemd and OS hardening are required |
| Path traversal/symlink race | canonicalization, ownership, directory FDs/openat, atomic staging | Process-level checks alone cannot eliminate TOCTOU; helper must close the race |
| Unauthorized deletion | no Central delete API, explicit operator workflow, backups/retention, helper allowlists | Manual/root operators remain capable of destructive action |
| Malicious image or mutable tag | exact digest allowlists and registry policy | Digest provenance/signing and vulnerability scanning are still required |
| Network escape | private internal network, exact routing allowlist, no production app network | Docker daemon/helper policy must reject post-start network changes |
| Nginx outage/config injection | dedicated include only, syntax test, atomic rollback, reload not recreate | Shared Nginx remains a blast-radius component; test in disposable environment |
| TLS key disclosure | TLS helper-only access, 0600 keys, no logs/central responses | ACME provider credential and host compromise require rotation |
| Audit tampering/failure | append-only restricted logs, sync/error handling, external collection | Root can tamper; ship logs to a separate trusted sink |
| Resource exhaustion | bounded body/CPU/memory, rate limits, per-school locks | Global admission limits and monitoring still required |

## Staged implementation and testing plan

### Stage 0 — discovery and policy freeze

Read-only inspect the VPS: Docker networks/containers, Nginx bind mounts and loader, certificate paths/renewal, MySQL topology, service users and filesystem ownership. Record exact values; do not infer them from local Compose. Freeze image, resource, domain and routing allowlists.

### Stage 1 — durable dry-run control plane

Add persistent Host Executor operation records, plan hashes, cross-process locks, audit rotation/forwarding, rate limits and signed plan envelopes. Keep all operations validation-only. Acceptance: malformed/unknown fields, replay, altered plan hash, wrong peer UID/GID, symlink paths and missing allowlists all fail closed.

### Stage 2 — filesystem helper only

Enable a disposable-school filesystem helper. It may create fixed directories and atomic managed files only. Acceptance: no path escape, no symlink race, ownership/mode verified, rollback tested, no existing school/Central files changed.

### Stage 3 — restricted MySQL helper

Use a disposable MySQL instance and restricted provisioning identity. Acceptance: school-scoped grants confirmed; existing databases/users cannot be altered; secrets never appear in logs or Central responses; retries are idempotent.

### Stage 4 — Docker helper and disposable Compose

Operate only on immutable approved images and generated Compose. Acceptance: app/web topology, networks, no published ports, no privileged/capability/host mounts, resource limits, health and rollback are verified. Explicitly prove no attachment to `educraft-docker_app-network`.

### Stage 5 — Nginx/TLS helpers

Use a disposable domain and existing shared Nginx staging path. Acceptance: `default.conf` and loader hashes unchanged, only one school include changes, syntax/reload rollback works, certificate renewal does not interrupt Great Blessings, Demo or Central CMS.

### Stage 6 — controlled canary and monitored rollout

One disposable school, then one approved canary. Keep Provisioner dry-run until all gates pass and an operator authorizes a separately reviewed apply build. Monitor Nginx, Docker, MySQL, disk, memory, audit and Central lease failures. Roll back helper capability—not merely the application—on incident.

## Security acceptance criteria for enabling apply mode

Apply mode is prohibited until all are evidenced in a disposable environment and reviewed:

1. No production credential is present in Central, Provisioner or Host Executor configuration.
2. Every helper has a distinct identity, private socket, fixed schema and independent authorization.
3. Docker helper proves exact digest/network/project/resource policy and cannot receive arbitrary Docker arguments.
4. MySQL helper proves least-privilege grants and secret non-disclosure.
5. Nginx helper preserves `default.conf`, the loader, Great Blessings, Demo and Central routes across success and rollback.
6. TLS helper proves private-key permissions, domain binding, renewal and failure recovery.
7. Durable idempotency, concurrency locks, lease cancellation and audit records survive process restart.
8. Symlink/TOCTOU, replay, unauthorized deletion, helper compromise and resource-exhaustion tests pass.
9. Backup, monitoring, alerting and operator recovery runbooks are tested.
10. `PROVISIONER_DRY_RUN=false` and `PROVISIONER_APPLY_ENABLED=true` are changed only by explicit change approval after the preceding evidence is signed off.

Until then, the existing Great Blessings, EduCraft360 Demo and Central CMS deployments remain outside the provisioning mutation boundary.

## Stage 2 implementation status

The standalone filesystem helper now exists as `cmd/fs-helper` and `internal/fshelper`. Its only accepted operations are signed `prepare_school_directory`, `write_managed_file` and bounded `rollback_school_directory`; it independently checks the key ID, HMAC domain, expiry, nonce, idempotency key, operation, canonical plan hash and `educraft-school-<slug>` identity. On Linux it opens the configured root and school directories with descriptor-relative `openat`/`mkdirat`, `O_NOFOLLOW` and fixed subdirectory/file allowlists. Managed files are written to exclusive temporary files, fsynced, atomically renamed and followed by descriptor synchronization. State uses a separate flock-protected durable record file, per-school locks, bounded admission and audit events omit content and signing keys.

This helper is intentionally not wired to the Host Executor or Provisioner, and its root must be a disposable operator-owned test root. Rollback only removes an empty tree created by this helper and marked with its private ownership marker; it never recursively deletes existing school data. Socket and state paths are permission/ownership checked. Filesystem checks still depend on the host kernel and a trusted service identity; a future privileged deployment must add an OS-level restricted helper boundary and revalidate the immutable plan immediately before use.

### Stage 2 signing-key trust model

The helper's `FS_HELPER_SIGNING_KEY` is a helper-bound secret, injected out of band by its service manager. It must not be copied to Central CMS, Provisioner, Host Executor, CI variables or source control. If the Host Executor is configured with the same key, compromise of that process would let an attacker sign any otherwise schema-valid prepare, managed-file or bounded rollback request. That is an explicit residual trust risk, not an authorization guarantee. Before any privileged deployment, use a distinct signer or an OS-mediated signing service whose policy binds the operation, school, immutable plan hash and deployment approval; rotate key IDs with overlap and revoke the old key. The helper continues to enforce the fixed operation/file/project allowlists independently and never accepts commands, Compose text or arbitrary paths.

The canonical plan hash is SHA-256 over the canonical JSON request with both `signature` and `plan_hash` cleared. This prevents self-referential hashes and remains stable across signing and JSON transport.

## Stage 3 — restricted MySQL helper

CI deliberately grants the disposable provisioning account `CREATE`, `CREATE USER`, the fixed schema privilege set, and `WITH GRANT OPTION` on `*.*` so the workflow can inspect and demonstrate the real MySQL limitation. This account is not a production credential; server-wide grant authority is a rollout blocker until replaced by a constrained broker or pre-created account pool.

The Stage 3 helper is implemented separately as `cmd/db-helper` and `internal/dbhelper`. It accepts only a signed `provision_school_database` envelope containing a validated school slug. The helper derives `educraft_school_<slug>` and `ec_<slug>` identifiers, enforces MySQL identifier bounds, creates only the derived schema/user, and grants an explicit schema-level privilege list without `GRANT OPTION`, global privileges, `FILE` or `SUPER`. Its ownership marker is a fixed-length SHA-256 binding of the school slug and operation nonce, so valid long nonces cannot overflow the marker column and unrelated schemas cannot be adopted. It uses durable idempotency, nonce replay protection, per-school `flock`, bounded request admission and synchronized secret-free audit records. It never accepts SQL, database names or usernames from callers and never drops existing databases/users.

`DB_HELPER_APPLY_ENABLED=false` is the default and the binary has no production connection configured by default. MySQL 8 integration is restricted to disposable CI infrastructure. The provisioning account must be separately created by an operator with only the privileges required by the tested sequence (`CREATE USER`, database/schema creation, metadata inspection, and authority to grant the fixed schema privilege list). MySQL does not scope `CREATE USER` by username prefix, and granting privileges to newly created schemas generally requires grant authority that is not itself school-scoped; therefore the database server cannot enforce the full school boundary. The helper's independent slug, ownership-marker and fixed-operation policy is mandatory, and a production account must be reviewed with `SHOW GRANTS` before use. A safer production design is a narrowly constrained privileged broker or pre-created account pool rather than assuming MySQL grants alone provide per-school account creation.

Generated passwords are delivered only through an injected `Handoff` boundary intended to call the filesystem helper over its private authenticated channel. They are not returned in HTTP responses, persisted in operation state or written to logs. The current standalone helper does not wire this handoff to live Provisioner/Host Executor execution; a failed handoff leaves a recoverable, non-destructive partial state requiring explicit retry or operator recovery. Sharing the DB helper signing key with Host Executor would allow a compromised signer to authorize schema-valid requests, so the key must remain helper-owned and separately rotated.
