# EduCraft360 Phase 2B Stage 4 — Restricted Docker Helper

Status: Stage 4A policy/model, Stage 4B authenticated read-only helper and Stage 4C.1 read-only Docker API adapter implemented. This document does not authorize Docker-socket access, container creation on the production VPS, Provisioner apply mode, or changes to the live Nginx/MySQL/Redis stack.

## 1. Current implementation baseline

The repository contains the Stage 4A Docker policy package and the Stage 4B
read-only Unix-socket helper; it still has no Docker client or daemon access.
The Host Executor (`host-executor/internal/executor`) validates typed deployment
requests and signed `validate_deployment` envelopes, persists durable operation
state, and returns dry-run plans. Its configuration requires immutable app/web
image allowlists, an approved routing network, resource ceilings, canonical
paths and a non-root peer policy.

The Provisioner builds `infra.DeploymentSpec` values in `provisioner/internal/provision/plan.go`, validates them in `provisioner/internal/infra/spec.go`, and renders the trusted Compose template through `provisioner/internal/infra/docker.go`. The existing `ComposeDocker` adapter invokes Docker Compose and is not a privileged security boundary: it must not receive a production Docker socket or be enabled for Stage 4 until replaced or placed behind this helper.

The filesystem and database helpers are separate packages and sockets. Their signed envelopes, nonce/idempotency records, per-school locks and secret-free audit behavior are the patterns Stage 4 should reuse conceptually, while retaining independent helper keys and policies.

## 2. Trust boundaries

```text
Central CMS / Provisioner
        | HTTPS/HMAC; typed plan only; no Docker API or socket
        v
Host Executor (dry-run policy and durable authorization)
        | private Unix socket; peer UID/GID + helper-owned HMAC envelope
        v
Docker Helper policy boundary
        | narrowly mediated local Docker API operations
        v
Dedicated Docker daemon or separately isolated broker
        |
        +-- school private networks, containers and named volumes only
        +-- no access to existing production containers/networks/resources
```

The Docker daemon is a privileged trust boundary. A process that can control a conventional Docker daemon is effectively root-equivalent on the host: it can mount host paths, create privileged containers, access the daemon socket, alter networks, inspect secrets and influence other containers. A private socket and non-root Unix user do not remove that risk. The helper must therefore be treated as privileged even when its process UID is not root.

Central, Provisioner and the Host Executor must never receive the Docker socket. The Docker helper must not receive the Central database credentials, MySQL root credentials, Nginx files, TLS private keys or arbitrary host filesystem paths.

## 2.1 Cross-daemon network topology

Two independent Docker daemons cannot share a Docker bridge network or its embedded DNS. The dedicated daemon must never attempt to attach a school container to `educraft-docker_app-network` or to the production daemon's `educraft360-school-routing` bridge.

The recommended design is a host-level, allowlisted gateway boundary:

```text
                         public HTTPS
                              |
                       existing educraft_nginx
                    (production Docker daemon)
                              |
               host-gateway address / fixed gateway port
                              |
       +----------------------+----------------------+
       | host-level school gateway (least privilege)  |
       | routing table: slug -> loopback endpoint     |
       +----------------------+----------------------+
                              |
             loopback-only, allocated high ports
                              |
                 dedicated/rootless Docker daemon
                              |
       +----------------------+----------------------+
       | school web: private net + no public interface |
       | school app: private net only                  |
       +----------------------+----------------------+
                              |
                restricted egress gateway
                    /                 \\
             MySQL proxy           Redis proxy
              (allowlist)            (allowlist)
                    \\                 /
                 existing production services
```

The school web container is connected only to its dedicated private network. Its service port is published only on a host loopback address/allocated port by the dedicated daemon; it is not bound to `0.0.0.0` and is not exposed by firewall rules. The gateway is the only component that reaches those loopback endpoints. Existing Nginx would require a separately reviewed route to the gateway's host-reachable address; it must not be placed on the dedicated Docker bridge and must not be recreated. The gateway must use an atomic, per-school routing table and reject unknown slugs, duplicate endpoints and stale operation labels.

| Alternative | Advantages | Risks/requirements | Decision |
|---|---|---|---|
| Attach the dedicated daemon to the production bridge | Simple DNS appearance | Impossible across independent daemons; encourages production-network access | Prohibited |
| Gateway container on the production daemon network | Nginx-side reachability is easy | New component can reach production bridge peers; cross-daemon endpoint/firewall complexity | Not preferred |
| Host-level gateway to loopback-only school endpoints | No bridge sharing; explicit routes and firewall boundary | Requires Nginx host-gateway route and fixed port allocator; gateway is security-sensitive | Recommended |
| Per-school host reverse proxy/socket | Strong route isolation | More processes, certificate and lifecycle complexity | Possible fallback |
| Public DNS/Internet hop between Nginx and schools | Works across daemons | Unnecessary exposure, TLS and replay surface, outage dependence | Prohibited |

The gateway firewall must deny external ingress to allocated loopback ports, deny forwarding from arbitrary interfaces, and allow only the existing Nginx container's host-gateway source and the dedicated daemon's local egress. DNS/service discovery is not inferred from Docker DNS: the helper owns a signed, durable slug-to-endpoint table and the gateway resolves only that table. If the gateway, route table or school health check is unavailable, Nginx returns a controlled 502/503; it must not fall back to another school or production service. Route activation and rollback are separate future operations and remain outside Stage 4A.

The gateway itself must not be granted the Docker socket. It should receive endpoint registrations through a private authenticated helper API or a root-owned, atomically replaced route directory. The exact host-gateway address, firewall rules and Nginx route mechanism are production blockers until verified against the VPS topology.

## 2.2 MySQL and Redis egress without production-network membership

School containers must not join the production application bridge to reach MySQL or Redis. The recommended path is a restricted egress proxy pair owned by a separately reviewed host service:

- The MySQL proxy accepts connections only from the dedicated daemon's host-facing address, validates the school identity/credential mapping, and forwards only to the existing MySQL service endpoint and port.
- The Redis proxy does the same for the approved Redis endpoint and port, with TLS/authentication where supported and command restrictions appropriate to the application.
- Neither proxy exposes a public listener. Host firewall rules allow only the dedicated daemon's egress interface and deny all other sources.
- The proxies must not provide a generic TCP forwarder, arbitrary destination, DNS rebinding path or access to other production bridge peers.
- Existing MySQL and Redis containers are not modified, restarted or attached to the dedicated daemon network.

The dedicated daemon's private school network can reach only the proxy gateway address. The app container receives only its school-specific database/Redis endpoint and credentials through the approved credential handoff; the web container does not receive database credentials. Connection attempts to `educraft_mysql`, `educraft_redis`, the production bridge subnet, Docker metadata endpoints and unrelated school endpoints must fail in disposable tests and in the production firewall policy.

If the existing services are not reachable from a narrowly constrained proxy without broad production-network membership, Stage 4 is blocked. Do not solve that problem by attaching school containers to `educraft-docker_app-network` or by publishing MySQL/Redis publicly.

## 3. Deployment model options

### Preferred production boundary: restricted broker plus dedicated daemon

Run the helper under a distinct service identity and expose a private Unix socket. The helper talks to a dedicated Docker daemon whose data root, Unix socket, network namespace and storage root are separate from the live daemon. A narrowly scoped broker or systemd unit owns that daemon. The helper sends only fixed typed operations to it.

This gives the strongest isolation from `educraft_nginx`, `educraft_mysql`, `educraft_redis`, Great Blessings and Demo. It still requires host-level review because the dedicated daemon may retain kernel and filesystem attack surface.

### Rootless Docker

Rootless Docker reduces direct host-root impact and is useful for disposable CI and possibly a dedicated production user. It does not make arbitrary Docker API access safe: the helper can still access that user's files, networks and containers, and kernel/container escape risks remain. Rootless mode also has storage, networking, health-check and systemd constraints that must be verified on the target VPS.

### Shared production daemon

Not acceptable for initial Stage 4. Even with a filtered API, a bug could affect unrelated containers or networks. It must remain prohibited until a separately reviewed broker can prove resource ownership and deny all existing production resources.

## 3.1 Secure credential handoff and rootless ownership

The DB helper's `Handoff` interface is not itself a secure transport. Before Docker apply work, it must be replaced by an authenticated, local protocol between the DB helper and filesystem helper, or by a one-time file-descriptor/opaque-reference handoff mediated by a rootless secret store. Central, Provisioner and Docker Helper must never receive the plaintext database password.

The planned sequence is:

1. DB Helper creates the school account and sends the credential once over its private authenticated channel to the filesystem helper.
2. Filesystem Helper writes a fixed `.env`/secret file into a school-owned named-volume staging area using atomic descriptor-relative writes and restrictive mode.
3. Docker Helper receives only the volume name, secret reference, school slug and plan hash. It mounts the pre-created named volume at the fixed application path; it does not read or return the secret.
4. The app container reads the secret at startup. The web container never receives database credentials.
5. Rotation creates a new versioned secret file, atomically switches the app's approved reference during a controlled operation, and records only version/fingerprint metadata. Old versions are retained until a tested grace period expires and are never logged.

For rootless Docker, the named volume's ownership must be mapped to the rootless daemon's subordinate UID/GID range and the application container's fixed non-root UID. The helper must validate the mapping before start and reject a volume with unexpected owner, mode, labels or mount source. A rootful helper must not chown arbitrary host paths. Handoff failure leaves the operation incomplete and recoverable; it must not return a password through HTTP or silently recreate an account.

## 3.2 Stable identity versus operation identity

`school_slug`, project name and derived resource names are stable deployment identity. An operation nonce is a transaction/replay identity and must never be used as the only ownership key. Every resource carries both stable labels and the creating operation nonce:

```text
educraft360.managed=true
educraft360.school_slug=<slug>
educraft360.project=<educraft-school-slug>
educraft360.plan_hash=<canonical-plan-hash>
educraft360.operation_nonce=<creating-operation>
```

Durable records store resource IDs, stable names, creation operation, plan hash, effective configuration hash and lifecycle state. Ownership verification requires all of: matching stable school/project labels, matching resource ID/name in the durable record, matching plan/configuration hash and an operation state that permits the requested action. A name match alone, or a marker alone, is never sufficient.

Persistent volumes are protected by a separate `persistent=true` label and retention policy. Automatic rollback may remove only an empty, helper-created ephemeral volume whose labels and operation match exactly. It must never remove a persistent school volume, a volume referenced by a later operation, or a resource lacking complete durable ownership evidence.

## 3.3 Canonical plan hash versus envelope signature

The deployment-plan hash and signed envelope are separate values:

1. Construct a typed `DockerDeploymentPlan` with fixed field names and no signature, nonce, expiry or transport metadata.
2. Serialize it as compact UTF-8 JSON using a stable field order defined by the Go struct; reject unknown fields and non-canonical reserialization at the helper boundary.
3. Compute lowercase hexadecimal SHA-256 over those exact bytes. This is `plan_hash` and is persisted in resource labels/state.
4. Construct the operation envelope containing the plan, plan hash, operation, nonce, idempotency key, expiry and key ID.
5. Sign `domain + "\n" + canonical envelope JSON` with the helper-owned HMAC key, excluding only the signature field. The envelope signature authenticates authorization metadata; it does not replace plan hashing.

Any future cross-language signer must use a published canonical serialization fixture and test vectors rather than relying on map ordering. Existing Host Executor and helper envelope/idempotency semantics remain unchanged; Stage 4 introduces a distinct Docker signing domain and key ID.

## 4. Fixed operation API

The helper must expose one private Unix-socket HTTP API, with peer credentials checked before routing. It must not expose a generic `/exec`, `/docker`, `/command`, Compose YAML or Docker CLI argument endpoint.

Initial operation allowlist:

| Route | Operation | Purpose |
|---|---|---|
| `GET /v1/healthz` | read-only | Process/configuration health; no Docker mutation |
| `POST /v1/docker/validate` | `validate_school_deployment` | Validate a typed immutable plan without Docker mutation |
| `POST /v1/docker/prepare` | `prepare_school_deployment` | Create only the exact private network and managed volumes |
| `POST /v1/docker/start` | `start_school_deployment` | Start the two approved services from a helper-generated spec |
| `POST /v1/docker/health` | `inspect_school_deployment` | Read-only exact container/network health |
| `POST /v1/docker/rollback` | `rollback_school_deployment` | Stop/remove only resources owned by the operation marker |

`validate` remains available in dry-run deployments. `prepare`, `start` and `rollback` must return `apply disabled` until a separately reviewed production gate enables them. No delete-all, prune, arbitrary volume, arbitrary network or arbitrary container operation is allowed.

### Typed request envelope

```json
{
  "version": 1,
  "nonce": "operation-nonce",
  "idempotency_key": "school-operation-attempt",
  "expires_at": "2027-01-01T12:00:00Z",
  "authorized_operation": "start_school_deployment",
  "plan_hash": "sha256-of-canonical-plan",
  "plan": {
    "school_slug": "alpha-school",
    "project_name": "educraft-school-alpha-school",
    "app_image": "registry/app@sha256:<64-hex>",
    "web_image": "registry/web@sha256:<64-hex>",
    "private_network": "educraft-school-alpha-school_private",
    "routing_network": "educraft360-school-routing",
    "web_alias": "educraft-school-alpha-school-web",
    "memory_mb": 512,
    "cpus": 1,
    "deployment_dir": "/approved/test/root/alpha-school",
    "storage_name": "educraft-school-alpha-school_storage",
    "bootstrap_name": "educraft-school-alpha-school_bootstrap"
  },
  "key_id": "active",
  "signature": "hex-hmac"
}
```

The canonical plan hash is computed over the plan only; operation nonce,
idempotency key, expiry, key ID and signature are envelope metadata and are
not part of plan identity. The helper recomputes the hash independently and
verifies the helper-owned key ID and HMAC domain. Stage 4A validates nonce and
idempotency syntax and expiry, but does not claim durable replay prevention;
durable nonce/idempotency enforcement belongs to the Stage 4B operation
boundary. Unknown JSON fields, trailing JSON, oversized bodies and unsafe
identifiers fail closed.

Responses contain request ID, operation state, owned resource names and health metadata only. They never contain Docker socket paths, environment secrets, database passwords, registry credentials or raw Docker API output.

## 5. Independent plan validation

The helper must validate every field even if the Host Executor already validated it:

- Project name exactly `educraft-school-<slug>`.
- Slug lowercase `[a-z0-9-]`, bounded length, no path separators or leading/trailing hyphen.
- App and web images are exact entries in separate immutable SHA-256 allowlists. Empty, duplicate, extra or incomplete allowlists fail closed.
- Private network exactly `<project>_private` and derived from the project name.
- Routing network exactly the explicitly configured `educraft360-school-routing`; reject `educraft-docker_app-network` unconditionally.
- Web alias exactly `<project>-web`.
- Resource limits are policy values, not caller-selected ceilings. Memory, CPU, pids, log size and operation timeout are bounded by helper configuration.
- Deployment directory is beneath the operator-owned helper root, canonicalized without symlink ancestors and bound to the school slug.
- Volumes are named resources derived from the project; arbitrary host bind mounts are rejected.
- Neither service joins the production-daemon routing bridge. Both services join only the dedicated private network; `routing_network` is retained as the approved external gateway identity and is not a Docker network membership request.
- No published host ports, host network, host PID/IPC, privileged mode, Docker socket mount, host device, added capability, unsafe security option or arbitrary sysctl.
- Health checks are fixed typed checks for the approved images; caller-provided shell commands are rejected.

The helper must construct the Docker request internally from this validated plan. It must never forward caller-supplied Compose YAML, Docker API JSON, command arrays or CLI flags.

## 6. Allowed container topology

Exactly two managed services are initially permitted:

| Service | Image | Networks | Volumes | Ports |
|---|---|---|---|---|
| `app` | approved app digest | `<project>_private` only | approved named storage/bootstrap volumes | none |
| `web` | approved web digest | `<project>_private` only | approved read-only/static or fixed storage mounts only | none in Stage 4A |

The web container's private-network alias is the derived web alias. The approved routing-network identity is consumed only by the future host-level gateway; it must not be created, modified or joined by the dedicated daemon. The helper must never attach to `educraft-docker_app-network` or any production network.

## 7. Resource and security policy

The helper-generated container spec must enforce:

- Immutable digest images only.
- `Privileged=false`.
- `NetworkMode` and `PidMode` unset except for the approved private network attachment.
- No host mounts; named volumes only, with labels binding them to project, school and operation marker.
- `CapAdd` empty and `CapDrop` fixed to the policy baseline.
- `no-new-privileges` enabled where supported.
- Read-only root filesystem where the approved images support it.
- Fixed non-root container user where image metadata and application behavior permit it.
- CPU, memory, pids and log-size limits from helper policy, never values above policy ceilings.
- Fixed restart policy and health-check intervals/timeouts.
- No host ports and no host devices.

The Docker API client must use per-operation contexts with bounded deadlines. Docker responses must be size-limited and parsed into typed records; raw daemon output must not be copied to audit logs.

## 7.1 Daemon identity and fail-closed Docker API policy

Before any operation, the helper must verify the configured daemon endpoint is the expected private Unix socket, reject symlinks and unsafe ownership/mode, call `/_ping` and inspect the daemon's server/version metadata, and verify the daemon identity against a pinned deployment/daemon fingerprint. A successful TCP connection or `/_ping` alone is not proof that the correct daemon is in use.

The Docker client must expose an allowlist of API actions internally (network inspect/create, volume inspect/create, container create/start/inspect/stop/remove and narrowly scoped health queries). It must reject arbitrary endpoint paths, query parameters, CLI arguments, raw JSON and user-provided command strings. Responses must be bounded and schema-validated.

Image validation requires both an exact configured digest reference and an inspect result whose immutable content digest matches it. Registry tags, mutable names, image IDs without a matching allowlisted digest and locally loaded unverified images are rejected. Image provenance/signature verification is a separate production gate; a digest alone proves immutability, not origin or safety.

Network creation/inspection requires the exact derived private network name, `internal` policy where supported, no ingress rules outside the plan and matching ownership labels. The routing network must be pre-existing, explicitly approved and verified as a gateway endpoint—not joined across daemons. Any daemon identity mismatch, unexpected resource, API error, label mismatch, unsupported security option or timeout fails closed and leaves the operation incomplete.

With the dedicated daemon/broker boundary, a compromised Docker Helper should be able to affect only the dedicated daemon's labeled namespace. It must not have a socket, network route or credentials that reach the production daemon. This guarantee is conditional on the dedicated daemon's data root, socket, host firewall and gateway being independently isolated; it cannot be claimed for a shared rootful production daemon.

## 8. Ownership, idempotency and rollback

Every created network, volume and container receives immutable labels:

```text
educraft360.managed=true
educraft360.school_slug=<slug>
educraft360.project=<project>
educraft360.operation_nonce=<nonce>
educraft360.plan_hash=<hash>
```

Before any mutation, the helper must inspect the exact name and labels. A same-name resource with missing or mismatched labels is an ownership conflict and must never be adopted.

Durable records must include operation, school, plan hash, nonce, resource IDs/names, state and timestamps. Required states are `received`, `validated`, `network_created`, `volumes_created`, `containers_started`, `healthy`, `failed`, `recovered` and `rolled_back`. State writes use atomic replacement, restrictive permissions, directory synchronization and cross-process locks.

Idempotent retry rules:

1. Same school, operation, idempotency key and plan hash may resume the recorded operation.
2. A different plan hash with the same key is rejected.
3. A reused nonce with a different request is rejected.
4. Completed operations return the recorded result without recreating resources.
5. Incomplete operations re-inspect labels and health before resuming.
6. Resources that cannot be proven helper-owned are never removed.

Rollback is bounded and compensating only. It may remove containers, networks and volumes created by the same operation nonce after verifying all labels and that no later operation owns them. It must never recursively delete host paths, prune Docker resources, remove production networks or stop unrelated containers. If ownership or dependency checks fail, rollback stops and requires operator recovery.

## 9. Audit and credential boundaries

Audit events contain operation, school slug, resource IDs/names, plan hash, state and error category. They must not contain environment values, registry tokens, Docker socket paths, database passwords or raw Docker inspect output. Audit write/sync failures fail closed.

The Docker helper has no database credential or filesystem-secret handoff. Database credentials continue through the separate DB-helper/filesystem-helper design. A future integration must pass only an opaque handoff reference or invoke the filesystem helper over its own authenticated socket; plaintext credentials must never transit Central, Provisioner, the Docker helper or ordinary HTTP responses.

## 10. Host privilege analysis and deployment choices

| Design | Benefit | Residual risk | Stage 4 decision |
|---|---|---|---|
| Shared rootful Docker daemon | Simple and familiar | Docker API is host-root equivalent; blast radius includes production | Prohibited |
| Rootless Docker daemon | Reduces host-root impact | User-level filesystem/network access and kernel escape risk remain | Disposable CI first; production requires review |
| Dedicated rootless daemon | Separates state and daemon resources | Still privileged within its user namespace; operational complexity | Preferred initial production candidate |
| Root-owned narrow broker + dedicated daemon | Strongest policy mediation and isolation | Broker/daemon compromise remains high impact; needs OS hardening | Preferred if rootless compatibility is insufficient |

The helper must run as a dedicated identity with `NoNewPrivileges`, `ProtectSystem`, `ProtectHome`, restricted address families, private socket ownership and no public TCP listener. The helper service must not be placed in the general Docker group unless the dedicated daemon/broker boundary has been separately approved. A Docker socket mount into the Provisioner or Host Executor remains prohibited.

## 11. CI integration plan

Add a separate Ubuntu 24.04 Docker-helper job rather than silently mixing privileged Docker tests into unrelated jobs:

1. Build the helper with the Go version from `host-executor/go.mod`.
2. Start a disposable rootless or isolated Docker daemon/container namespace.
3. Create a temporary deployment root and unique CI project prefix.
4. Use approved local test images addressed by immutable digests; reject tags in the test fixture.
5. Run validation, prepare, start, health, idempotent retry and rollback tests.
6. Assert exactly two managed services, private/routing network membership, no published ports, no privileged settings, exact labels and resource ceilings.
7. Create a second school and prove network/container/volume isolation.
8. Attempt hostile requests: arbitrary command, Compose YAML, production network, host mount, socket mount, privileged mode, extra capability, tag image, digest not allowlisted, published port and altered plan hash. Every request must fail before Docker mutation.
9. Kill/restart the helper between states and verify recovery never reports success without re-inspection.
10. Always clean only resources labeled with the CI operation marker; fail if cleanup discovers unlabeled or unrelated resources.

Required integration assertions include:

- Real web-to-app communication across the school private network, with the app unreachable from the routing/gateway side.
- Gateway reachability from the existing-Nginx test substitute without relying on cross-daemon bridge DNS.
- MySQL/Redis proxy reachability only from the app path; direct production-network, unrelated-school and metadata endpoints denied.
- Two schools cannot see or connect to each other's containers, networks, volumes, gateway routes or data endpoints.
- Stable labels and durable resource IDs survive an operation retry; a mismatched label, plan hash or school identity is rejected.
- Injected failures after network creation, volume creation, container creation, start, health verification and route registration leave no false success and recover only owned resources.

Tests that use a normal GitHub-host Docker daemon may validate typed policy, digest/image behavior, private topology and resource labels. They must not be treated as proof of production isolation. Rootless networking, daemon separation, host firewall rules, gateway-to-existing-Nginx routing and egress restrictions require a dedicated disposable rootless-daemon job or a controlled Linux test host. No test may use the production socket or live services.

The existing Host Executor, filesystem-helper, DB-helper and Provisioner unit/race/integration suites remain required. No production credentials, VPS access, Docker socket or live deployment may be used by CI.

## 12. Staged implementation plan

### Stage 4A — policy and typed model

Define `DockerDeploymentPlan`, operation envelopes, label schema, resource policy and canonical hashing. Add pure validation tests. No Docker client and no socket.

### Stage 4B — read-only broker foundation

Implement peer authentication, signed envelope verification, durable state, locks, audit and read-only `validate`/`healthz`. Add malformed request, replay, ownership and privilege-policy tests.

### Stage 4C — disposable Docker adapter

Add a narrow Docker API client behind an injected interface. Implement prepare/start/health against a dedicated disposable daemon only. Add Linux integration tests and forced failure injection.

### Stage 4D — bounded rollback and restart recovery

Implement label-verified compensating rollback, interrupted operation recovery and resource ownership conflict tests. Keep apply disabled by default.

### Stage 4E — security review gate

Review daemon isolation, systemd policy, image provenance, rootless compatibility, storage paths, labels, network behavior, cleanup and audit handling. Do not connect to the production daemon.

### Stage 4F — production decision

Only after disposable evidence and operator approval may a separately deployed helper be considered for a canary. The existing live containers and networks remain outside its resource namespace.

## 13. Acceptance criteria before any production apply mode

- No shared production Docker socket is mounted into Central, Provisioner or Host Executor.
- Dedicated daemon/broker boundary is deployed and independently reviewed.
- All resource names and labels are derived from validated school identity.
- Exact digest, network, volume, capability, port, mount and resource policy tests pass.
- Existing production containers and networks are proven unreachable to the helper.
- Restart, replay, conflict, timeout, partial failure and rollback tests pass.
- Audit records are synchronized and secret-free.
- Root-equivalent Docker risk is accepted by an explicit operator decision.
- Filesystem and database credential handoffs are implemented as separate authenticated transports, not assumed from interfaces.
- `PROVISIONER_DRY_RUN=true`, `PROVISIONER_APPLY_ENABLED=false` and `DB_HELPER_APPLY_ENABLED=false` remain unchanged until a separate change approval.

Until these criteria are evidenced, Stage 4 remains design-only and the Great Blessings, EduCraft360 Demo, Central CMS, `educraft_nginx`, `educraft_mysql` and `educraft_redis` deployments must not be modified.

## 14. Stage 4A implementation contract

Stage 4A implements only the typed policy boundary in
`host-executor/internal/dockerhelper`; it does not open a Docker socket or
perform any operation. The executable contract is the Go JSON model, not a
caller-supplied Compose document. `DockerDeploymentPlan` contains nested
`network`, `app`, `web`, `volumes` and `resources` objects. The network object
includes the required boolean `private_internal`; validation rejects a plan
unless it is true. The app and web must use exactly the derived private
network. The configured routing-network identity is retained for the future
host-level gateway and is not attached to either container. `educraft-docker_app-network`
is rejected unconditionally.

The plan hash is SHA-256 of the UTF-8 bytes produced by Go's deterministic
`encoding/json.Marshal(DockerDeploymentPlan)` representation. The hash covers
the complete plan, including all nested policy fields and sorted JSON map
keys; it excludes operation metadata, timestamps, signatures and the envelope
itself. `DockerOperationEnvelope` signs the domain-separated bytes
`educraft360-host-executor/v1/docker-operation-envelope + "\\n" +` the same
JSON representation with the `signature` field empty. This preserves the
existing HMAC/nonce/expiry conventions while keeping plan identity independent
from an operation attempt.

The pure validator enforces exact digest allowlists, derived names, absolute
paths under the configured root, fixed health checks, bounded resources,
named-volume-only mounts, no host integration, no capabilities, no published
ports and strict JSON decoding (unknown fields, trailing values and payloads
over 128 KiB fail). `DockerResourceIdentity` is for a future executor's label
and durable-record checks; persistent resources cannot be rolled back through
the pure ownership predicate unless a future, separately authorized policy
explicitly allows it.

## 15. Stage 4A decision and unresolved production blockers

Stage 4A can begin independently and safely because it is limited to pure typed-plan validation, canonicalization test vectors, label/resource policy definitions, envelope verification, fake-client tests and disposable CI fixtures. It must not open a Docker socket, create containers, configure gateways or alter the existing workflow's apply-mode settings.

Production apply remains blocked by explicit unresolved questions:

1. The VPS host-gateway address and firewall path from `educraft_nginx` to a host-level school gateway are not verified.
2. A secure MySQL/Redis egress proxy path that does not expose the production bridge is not implemented or approved.
3. Rootless versus dedicated-daemon feasibility, subordinate UID/GID mappings, storage paths and daemon identity pinning are not verified on the VPS.
4. The existing Nginx route activation mechanism for gateway endpoints is not changed or tested in production.
5. The filesystem/DB credential handoff protocols are interfaces and designs, not completed Docker secret delivery.
6. The Docker helper's root-equivalent impact requires explicit operator acceptance and an independently isolated daemon/broker; a private socket alone is insufficient.
7. Image provenance/signature verification, backup/retention policy and gateway failure recovery require separate sign-off.
8. The existing Provisioner Compose template still models the legacy web-to-routing-bridge topology. It must not be used with this policy until a future runtime stage maps it to the dedicated private network plus host-level gateway; the Stage 4A/4B packages do not silently translate or execute that legacy layout.

No Stage 4 implementation should claim that school containers can reach existing MySQL, Redis or Nginx until these paths are tested in a disposable topology that mirrors the production daemon separation.

## 16. Stage 4B read-only helper boundary

Stage 4B adds `cmd/docker-helper` and the `dockerhelper.Service` Unix-socket
service. It exposes only `GET /v1/healthz` and `POST /v1/docker/validate`.
The health response reports helper health and explicitly reports that no
Docker daemon is connected. The validation endpoint authenticates peer
credentials, strictly decodes a `DockerOperationEnvelope`, verifies the
Stage 4A policy and HMAC domain, records a durable validation state and audit
event, and returns only a plan hash and stable deployment identity. It never
opens a Docker socket, contacts a daemon, executes Compose or changes any
resource.

Replay and idempotency records are stored atomically under a locked state
file. A matching school/operation/idempotency key and plan hash is an
idempotent retry; a conflicting plan or reused nonce is rejected. Recovery
marks interrupted validation records as `recovered`, never as successful.
The Stage 4B service has an independent signing key configuration and does not
reuse filesystem-helper or database-helper keys. Its systemd example grants
no Docker-group membership or host command access.

On Linux, Stage 4B state, lock and audit paths use descriptor-relative
component traversal with `openat`, `O_NOFOLLOW`, `O_CLOEXEC` and
`O_DIRECTORY`. Open descriptors are checked with `fstat` for regular-file or
directory type, executor ownership, restrictive permissions and a single hard
link. State replacement uses an `openat`-created private staging file,
descriptor `fsync`, `renameat` within the verified parent descriptor and parent
directory synchronization. Locks and audit appends remain bound to their
opened descriptors. The Linux test suite exercises symlink, parent replacement,
hard-link, audit substitution and staging-file attacks.

Non-Linux builds retain the existing checked portable implementation for local
development only; they are not a substitute for the Linux production service.
The remaining Linux limitation is the unavoidable race between an initial
policy/configuration inspection and service startup; runtime state operations
are anchored to descriptors and fail closed when descriptors no longer match
the required type, owner, mode or link count.

## 17. Stage 4C.1 read-only Docker API adapter

Stage 4C.1 adds a narrow `ReadOnlyDockerClient` with only daemon identity,
container inspect, network inspect, volume inspect and composed deployment
inspection methods. It accepts only an explicitly configured Unix socket;
production socket paths, TCP endpoints, Docker environment variables and
default contexts are not used. Before every resource inspection it calls
`/_ping`, `/version` and `/info`, then requires the configured daemon ID to
match exactly. Responses are bounded, status-checked and decoded into typed
records. No generic request method is exposed.

Inspection is independent of names alone: managed/school/project/plan/nonce
labels, exact derived names, immutable image references, private-network
membership and volume persistence are checked together. The routing bridge is
rejected as container membership. Persistent volumes are inspected but are
never treated as disposable. The adapter is not wired into the Stage 4B HTTP
service and does not authorize or perform any mutation.
