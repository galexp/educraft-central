# EduCraft360 Phase 2B Stage 4C.2 — Restricted Docker Resource Creation

Status: design only. This document does not authorize Docker mutations, a
Docker-socket mount in production, Provisioner apply mode, or changes to the
live Nginx, MySQL or Redis deployments.

## 1. Decision summary

Stage 4C.2 must use a dedicated rootless Docker daemon, with its own service
identity, data root, Unix socket, network namespace and storage root. A narrow
Docker Helper may communicate with that socket only after peer authentication,
signed operation authorization, durable idempotency and daemon identity
verification. The helper must never use `DOCKER_HOST`, a Docker context, a TCP
endpoint, `/var/run/docker.sock`, `/run/docker.sock`, Docker Compose or a shell.

Rootless Docker is preferred for the first disposable implementation. If the
VPS cannot provide the required networking or storage behavior, a separately
reviewed root-owned broker in front of a dedicated daemon is the fallback. A
shared rootful production daemon is prohibited: access to its API is
effectively host-root access even when the caller is non-root.

Stage 4C.2 creates only resources in the dedicated daemon's namespace. It does
not join or modify `educraft-docker_app-network` or the production daemon's
`educraft360-school-routing` bridge.

## 2. Trust boundaries and isolation

```text
Central CMS / Provisioner
        | typed signed envelope; no Docker API
        v
Host Executor / Docker Helper policy boundary
        | peer UID/GID + Docker-specific HMAC; durable state and audit
        v
Dedicated rootless Docker Helper service identity
        | one verified private Unix socket; fixed API allowlist
        v
Dedicated rootless Docker daemon
        | separate data-root, network namespace and storage
        +--> school private networks, volumes and containers only
        +--> future host gateway via loopback-only allocated endpoint
        +--> restricted MySQL/Redis egress proxies only

Existing production daemon (`educraft_nginx`, MySQL, Redis)
        | remains outside the helper socket, data root and network namespace
```

Daemon ID verification is not an isolation boundary. A malicious or
misconfigured daemon can report an expected ID. Isolation depends on the
systemd service identity, socket ownership, mount namespace, daemon data root,
firewall, network namespace and absence of production credentials. These must
be inspected independently before any apply gate.

Required service controls:

- Dedicated unprivileged UID/GID with no `docker` group membership.
- `PrivateNetwork`, `ProtectSystem=strict`, `ProtectHome=true`,
  `NoNewPrivileges=true`, `PrivateDevices=true`, restricted writable paths and
  `RestrictAddressFamilies=AF_UNIX` for the policy helper where compatible.
- Rootless daemon socket and data root owned only by the dedicated service
  identity; no bind mount of the production Docker socket or data root.
- Empty `DOCKER_HOST`, `DOCKER_CONTEXT` and Docker CLI configuration; the
  helper constructs its Unix transport explicitly.
- Socket path must be canonical, non-symlinked, owned by the expected service
  identity and non-world-accessible. Production socket aliases are rejected.
- The daemon's data root, PID file, containerd socket and network namespace
  must not overlap the production daemon.

## 3. Fixed mutation contract

All requests use the existing Docker-specific signed envelope and canonical
`DockerDeploymentPlan`. The helper independently validates every field with
Stage 4A rules, then scopes the operation to the validated school slug,
project name, plan hash and nonce. No request contains Compose YAML, a raw
Docker JSON body, a command, a host path or arbitrary API path.

The only proposed mutation operations are:

| Operation | Effect | Required preconditions |
|---|---|---|
| `prepare_school_network` | Create or adopt exactly `<project>_private` | Exact derived name, `internal=true`, ownership labels, no production network |
| `prepare_school_volumes` | Create exactly storage and bootstrap named volumes | Exact derived names, labels, persistence policy, no host bind source |
| `create_school_containers` | Create exactly `app` and `web` | Approved digests, fixed mounts, user, health checks, limits and networks |
| `start_school_containers` | Start only the two owned containers | Re-inspection proves identity and configuration; no restart of unrelated resources |
| `inspect_school_deployment` | Read-only state and health inspection | Same ownership and daemon checks; no mutation |

`prepare`, `create` and `start` are separate durable transitions. A retry
returns the existing operation result when school, operation, idempotency key
and plan hash match. A conflicting hash, reused nonce or ownership mismatch
returns a conflict and performs no mutation. There is no generic delete,
prune, exec, pull, build, network-connect, volume-remove or arbitrary inspect
operation.

### 3.1 Internal Docker API allowlist

The future adapter may call only these typed endpoints on the verified daemon:

- `/_ping`, `/version`, `/info` for daemon identity.
- `GET /networks/{derived-private-name}` and `POST /networks/create` with a
  helper-generated body only.
- `GET /volumes/{derived-volume-name}` and `POST /volumes/create` with a
  helper-generated body only.
- `GET /containers/{derived-name}/json` and
  `POST /containers/create`, `/containers/{id}/start` with helper-generated
  bodies only.
- Narrow health/state inspection endpoints required by the fixed operation.

The client must not expose a method accepting an arbitrary path, query,
headers, JSON body, CLI argument or Docker command. Every response is bounded,
typed and checked for HTTP status, required fields and ownership metadata.

## 4. Resource ownership and lifecycle

Stable identity is derived from the validated school slug:

```text
project       = educraft-school-<slug>
private net   = <project>_private
app           = <project>-app
web           = <project>-web
storage       = <project>_storage
bootstrap     = <project>_bootstrap
```

Every resource must carry immutable labels:

```text
educraft360.managed=true
educraft360.school_slug=<slug>
educraft360.project=<project>
educraft360.plan_hash=<canonical-plan-hash>
educraft360.operation_nonce=<creating-operation>
educraft360.resource_kind=network|volume|container
educraft360.persistent=true|false
```

Durable operation records additionally contain resource IDs, resource names,
operation, school, plan hash, lifecycle state, creation time and the latest
verified configuration hash. Name equality is never ownership proof. A
same-name resource with missing, extra-conflicting or mismatched labels is an
ownership conflict and is not adopted or modified.

Persistent volumes have a retention marker and are never removed by automatic
failure cleanup. Only an explicitly approved future migration operation may
change their contents; rollback can remove no persistent volume. Disposable
containers and an empty helper-created private network may be removed only if
all labels, IDs, plan hash and operation nonce match and no later operation
references them.

## 5. Operation sequencing and recovery

1. Authenticate peer and verify the Docker-specific envelope.
2. Acquire the per-school durable lock and reserve the idempotency key.
3. Verify the dedicated daemon identity and socket again.
4. Recompute and validate the complete Stage 4A plan.
5. Inspect exact resource names and labels; reject conflicts.
6. Create the private network, then volumes, then containers, recording each
   durable transition after synchronized state writes.
7. Re-inspect every resource and health state before reporting success.
8. On restart, incomplete states are recovered by inspection; no state is
   inferred as successful from a partial record.

Failure handling is compensating and bounded. It may stop/remove only
operation-owned disposable containers and an unreferenced ephemeral network.
It never deletes persistent volumes, host directories, databases, credentials,
production networks or unrelated containers. If ownership cannot be proven,
cleanup stops and requires operator recovery.

## 6. Network and gateway architecture

Both school containers use only their dedicated private network. The dedicated
daemon must not join the production application bridge or the production
routing bridge. The future host-level gateway is a separate component:

```text
educraft_nginx (production daemon)
        | reviewed host-gateway route
host-level gateway / atomic slug->endpoint table
        | firewall permits only Nginx source
loopback-only allocated port
        | dedicated daemon published endpoint
school web <-> school private network <-> school app
```

Endpoint allocation must use a durable lock, an explicit non-overlapping high
port range and a reservation record containing school, project, container ID,
operation and expiry. Binding is loopback-only; external ingress and arbitrary
forwarding are denied. Nginx receives an atomic per-school route update and
returns 502/503 on missing, stale or unhealthy routes; it never falls back to
another school.

MySQL and Redis are reachable only through separately reviewed, fixed-destination
egress proxies. The app's private network may reach only the proxy addresses
and ports. The web container receives neither database credentials nor proxy
administration access. The proxies are not generic TCP forwarders and cannot
resolve production container names or arbitrary destinations.

Rootless Docker may require slirp4netns or pasta and may not support the same
published-loopback, MTU, firewall or network-isolation semantics as rootful
Docker. These limitations must be tested on the target Ubuntu kernel; no
production gateway decision can rely on rootless behavior observed only on a
developer laptop.

## 7. Persistent data and credential safety

- Database credentials are created by the DB helper and delivered through the
  separate authenticated DB/filesystem-helper handoff. Central, Provisioner
  and Docker Helper receive only an opaque reference or fingerprint.
- Secret files are written atomically into approved school-owned storage with
  restrictive mode and fixed ownership before app start. The web container
  never mounts the secret volume.
- Persistent storage is retained across failed starts, retries and upgrades.
- A failed container creation does not imply a failed volume; volume state is
  inspected and preserved.
- Rotation creates a versioned secret and a controlled app reference switch;
  old versions remain until a separately approved retention process.
- Backups, restore tests and deletion authorization are outside this stage and
  are production blockers.

## 8. Disposable Linux CI strategy

Ordinary GitHub Actions may run fake Unix-socket API tests with a deterministic
fake daemon identity. These tests cover request allowlists, identity mismatch,
ownership labels, plan tampering, resource naming, idempotency and cleanup
logic without touching Docker.

Mutation integration requires a genuinely isolated disposable daemon job:

- Start a rootless daemon with a temporary data root, temporary Unix socket,
  separate network namespace and a pinned test daemon identity.
- Set `DOCKER_HOST` and Docker contexts explicitly only inside the isolated
  test process; the helper must still receive its configured Unix socket.
- Assert the socket is not the runner default and fail if the daemon cannot be
  started or identity cannot be pinned. Do not silently fall back to the
  runner daemon.
- Create only two disposable schools with unique CI operation labels.
- Verify private-network membership, exact resource labels, idempotent retry,
  cross-school rejection and persistent-volume retention.
- Inject failures after each transition and verify recovery never reports
  success or deletes persistent resources.
- Cleanup only resources whose complete labels and CI operation marker match;
  fail the job on any unlabeled or unrelated resource.

Rootless networking, gateway reachability, MySQL/Redis egress and firewall
behavior require a dedicated Linux runner or privileged disposable VM. They
cannot be proven by a normal runner Docker daemon. No CI job may access the
production VPS or production socket.

## 9. Threat model

| Threat | Preventive controls | Verification |
|---|---|---|
| Docker socket compromise | Dedicated rootless daemon, private socket, no production data root | Socket identity, systemd and namespace tests |
| Cross-school access | Derived names, complete labels, per-school locks and plan hash | Two-school ownership/conflict tests |
| Image substitution | Exact digest allowlists and inspect digest match | Mutable-tag, wrong-digest and image-ID tests |
| Network escape | Private internal network, no host network, fixed egress proxy | Network membership and egress tests |
| Privilege escalation | Rootless identity, no privileged mode/capabilities, no socket mounts | Container policy inspection |
| Persistent-volume deletion | Persistent labels, retention policy, rollback prohibition | Failure and cleanup tests |
| Name collision | Derived names plus ownership metadata | Same-name foreign-resource tests |
| Partial deployment | Durable transitions, restart inspection, bounded compensation | Failure injection after each step |
| Replay/idempotency failure | Signed nonce, durable reservation, per-school lock | Restart, concurrent and conflicting retry tests |
| Gateway exposure | Loopback binding, port allocator, firewall and atomic routing table | Gateway and firewall tests on isolated Linux host |

## 10. Unresolved decisions and acceptance gates

Before mutation code is enabled, operators must decide and verify:

1. Rootless daemon networking mode and its support for loopback gateway paths.
2. Dedicated daemon data-root, subordinate UID/GID mappings and backup policy.
3. Exact host-gateway implementation, firewall rules and Nginx route update.
4. Restricted MySQL/Redis proxy design and credential-handoff protocol.
5. Image provenance/signature verification beyond digest pinning.
6. Port allocation, TLS termination and gateway failure recovery.
7. Privileged broker requirement if rootless Docker cannot satisfy isolation.

Stage 4C.2 is not ready for implementation until fake API tests, isolated
rootless-daemon tests, ownership/recovery tests and an independent security
review pass. No apply-mode setting may change while any gate is unresolved.

## 11. Final audit findings and corrections

The design is compatible with Stage 4A policy validation, Stage 4B signed
Unix-socket authorization and Stage 4C.1 read-only daemon inspection. Those
components remain separate: the Stage 4C.1 client is an internal library and
is not an authenticated mutation endpoint. No current implementation creates
or modifies Docker resources.

The following clarifications are mandatory before mutation work:

- `PrivateNetwork=true` and `RestrictAddressFamilies=AF_UNIX` apply to the
  policy helper, not blindly to the rootless Docker daemon. The daemon needs
  only the network capabilities explicitly required by its rootless runtime;
  its systemd unit must still have a separate data root, identity and socket.
- Gateway listeners must bind explicitly to loopback IPv4 and IPv6 as chosen
  by the operator. Binding `127.0.0.1` does not protect an accidental
  `[::]:port` listener. If IPv6 is not required, disable it for the gateway
  and firewall; otherwise reserve and firewall both address families.
- A route reservation is not proof of reachability. The gateway must verify
  the owned container ID, loopback address family/port, health state and
  expiry before publishing an Nginx route.
- Retries may reuse an existing persistent volume only after complete label,
  ID, school, plan and durable-record verification. Reinstallation with a
  different plan is a new migration decision, never an implicit overwrite.
- Credential retries must return an opaque existing handoff reference or a
  controlled rotation result. They must never generate a replacement password
  for an already-owned account without an explicit rotation operation.

## 12. Unresolved decision table

| Decision | Recommended choice | Security implications | Required verification | Blocks 4C.2A? | Blocks 4C.2B? | Blocks production? |
|---|---|---|---|---|---|---|
| Docker daemon mode | Dedicated rootless daemon | Reduces host-root blast radius but retains user/daemon risk | Rootless identity, data-root and namespace inspection | No | Yes | Yes |
| Socket ownership | Dedicated UID/GID, mode 0660 with one authorized group | Socket compromise controls all daemon resources | `fstat`, service identity and peer tests | No | Yes | Yes |
| Daemon data root | Operator-owned path separate from production | Prevents resource/database overlap | Mount and path comparison on Linux runner/VPS | No | Yes | Yes |
| Gateway transport | Host-level gateway to loopback-only endpoints | Avoids cross-daemon bridge sharing; gateway is sensitive | IPv4/IPv6 bind, firewall and route atomicity tests | No | Yes | Yes |
| IPv6 policy | Explicitly disable IPv6 or reserve/firewall `::1` independently | Prevents accidental public IPv6 exposure | Socket/listener and firewall inspection | No | Yes | Yes |
| Rootless networking | Documented slirp4netns/pasta choice | MTU, loopback publishing and firewall semantics differ | Disposable Ubuntu kernel test | No | Yes | Yes |
| MySQL/Redis access | Fixed-destination, school-aware egress proxies | Avoids production bridge membership; proxy compromise remains sensitive | Destination, credential and cross-school tests | No | Yes | Yes |
| Persistent storage | Never automatic-delete; explicit migration/retention policy | Protects student data from rollback/retry cleanup | Failure, restart, reinstall and backup tests | No | Yes | Yes |
| Credential handoff | Authenticated DB-helper/filesystem-helper opaque reference | Prevents plaintext through Central/Provisioner/Docker Helper | Rotation, retry and crash tests | No | Yes | Yes |
| Image provenance | Digest plus separately approved provenance/signature policy | Digest alone does not prove origin | Admission and provenance tests | No | Yes | Yes |
| Privileged broker fallback | Only if rootless cannot satisfy network/storage requirements | Broker compromise is high impact | Independent broker threat review and syscall policy | No | Yes | Yes |
| CI daemon | Dedicated disposable rootless daemon or isolated VM | Runner default daemon is not proof of production isolation | Pinned socket/data-root/identity; fail if unavailable | No | Yes | Yes |

## 13. Stage gates

### Stage 4C.2A — contracts and fake enforcement

Stage 4C.2A is ready to begin independently. It may implement only:

- typed network, volume, container, start and inspection request/response
  contracts;
- independent Stage 4A validation and label/ownership predicates;
- durable lifecycle, idempotency, locking and recovery models;
- a fake Docker HTTP API and negative security tests; and
- configuration and systemd-policy validation without a daemon connection.

4C.2A must not call Docker, create resources, expose a mutation endpoint or
enable any apply setting.

### Stage 4C.2B — isolated disposable mutations

4C.2B is blocked until all of the following are evidenced on Ubuntu:

1. A dedicated rootless daemon starts with a temporary data root and socket
   that cannot resolve to the runner default or any production path.
2. The helper's peer identity and the daemon's pinned identity are verified;
   stopping or replacing the daemon fails closed.
3. The daemon's network namespace, data root, storage and socket are distinct
   from every other daemon.
4. Two schools can be created and inspected without cross-school access,
   production bridge membership or unexpected network egress.
5. Failure injection after every lifecycle transition recovers without false
   success and never deletes persistent volumes.
6. Resource cleanup removes only complete CI-owned labels and leaves foreign
   and persistent resources untouched.

If any prerequisite cannot be established, the CI job must fail or report the
stage unavailable; it must not silently use the GitHub runner's default Docker
daemon.

Actual production mutation is additionally blocked by the unresolved gateway,
IPv4/IPv6 firewall, MySQL/Redis proxy, credential handoff, backup and image
provenance decisions in the table above.

## 14. Implementation milestones

1. Freeze typed operation and label schemas; publish canonical test vectors.
2. Implement a dedicated-daemon systemd sandbox and identity probe only.
3. Implement network and volume preparation behind a fake Docker API.
4. Add durable operation transitions, ownership conflicts and persistent-data
   retention tests.
5. Add typed container-create/start requests with no caller-controlled Docker
   configuration.
6. Run the isolated rootless Linux CI job with failure injection and cleanup
   assertions.
7. Design and separately review gateway and egress-proxy integration.
8. Conduct threat-model review and operator acceptance; only then consider a
   disposable canary. Production VPS apply remains disabled throughout these
   milestones.

## 15. Stage 4C.2A simulation boundary

Stage 4C.2A implements only internal `MutationRequest`, `MutationPlan`,
`PlannedResource`, lifecycle and in-memory `Simulator` contracts. The planner
derives every resource from the validated `DockerDeploymentPlan` and emits the
complete school/project/plan/nonce/persistence ownership labels. The simulator
models conflicts, idempotent retries, per-instance serialization, partial
failure and recovery-required states; it never imports or invokes the
read-only Docker client and never opens a Docker socket.

Persistent volume ownership is stable across operation nonces and plan-hash
changes when school, project, resource kind/name and persistence metadata match;
plan changes still require an explicit migration decision before contents are
changed. Disposable resources remain bound to their creating operation nonce.
Simulated rollback removes no persistent volume. Signed simulation requests
reuse the Docker-specific envelope validator and are not exposed through the
Stage 4B HTTP service.

## 16. Stage 4C.2B rootless environment verification

The repository includes a fail-closed `RootlessEnvironmentSpec` verifier and
disposable fixture tests, but it does not start or connect to a Docker daemon.
The verifier checks an explicitly configured socket, data root, runtime
directory, non-root service UID, pinned daemon ID, rootless metadata, socket
ownership/mode, canonical path separation and empty ambient Docker
configuration. Production socket aliases, overlapping production roots,
symlinked sockets, unexpected privileges and missing identity are rejected.

The Ubuntu CI step runs these deterministic checks. It is not evidence that a
rootless daemon can safely run on the VPS. A future isolated-daemon job must
create a temporary rootless service identity, data root, runtime directory,
network namespace and Unix socket; fail if it cannot pin and verify those
values; and never fall back to the runner's default Docker daemon. Real
mutation testing remains blocked until that job and independent OS/firewall
inspection pass.

## 17. Stage 4C.2B final verification boundary

The rootless verifier has three deliberately different evidence classes:

1. `RootlessEnvironmentSpec` is operator- or harness-supplied configuration and
   remains untrusted until validation succeeds. It requires an absolute,
   explicitly selected Unix socket, separate data/runtime roots, non-root
   service UID and GID, and a pinned daemon identity.
2. `RootlessEnvironmentObservation` is evidence collected by the verifier (or
   a test fixture). It covers socket type, `lstat` ownership/mode, canonical
   paths, existence, rootless identity, privilege state and namespace evidence.
   Fixture observations exercise rejection logic; they cannot prove isolation
   on a real host.
3. A future authenticated Docker probe may independently verify daemon identity
   and read-only API behavior. This verifier does not perform that probe and
   never opens a Docker socket.

The verifier rejects root UID/GID, mismatched socket UID/GID, group/world socket
permissions, symlink sockets, canonical socket aliases, production socket or
data-root overlap, ambient `DOCKER_HOST`/`DOCKER_CONTEXT`, missing roots,
missing namespace evidence and privileged-access observations. It requires the
canonical socket to equal the configured path; a safe-looking alternate socket
is not accepted. These path checks do not defeat a later filesystem replacement
race. A production executor must retain descriptor-relative/openat-style
protections and revalidate the descriptor at connection time.

Rootless networking (slirp4netns/pasta), network namespaces, firewall policy,
subordinate UID/GID mappings, systemd sandboxing and mount isolation remain
runner/operator properties. Directory names, daemon IDs and fixture booleans do
not establish them. The normal GitHub runner daemon is never an acceptable
fallback, and the workflow's `TestRootlessEnvironment` step is deterministic
contract coverage only.

### Readiness levels

| Level | Meaning | Current status |
|---|---|---|
| 1 — Contract verified | Pure validation and adversarial fixture tests pass; no daemon is contacted. | **Achieved locally/CI** |
| 2 — Real environment verified | A dedicated non-root rootless daemon on an isolated disposable Ubuntu runner has its socket, UID/GID, data/runtime roots, daemon identity, privileges, namespaces and network policy independently observed. | **Not achieved; requires dedicated runner** |
| 3 — Disposable mutations authorized | A separately reviewed typed mutation adapter passes ownership, isolation, recovery and cleanup tests against that verified daemon. | **Blocked** |

Level 1 must never be reported as Level 2 or Level 3. A real-runner job must
fail, rather than skip or fall back, when it cannot establish the dedicated
socket, rootless service identity, separate data-root/runtime directory,
namespace isolation, firewall policy and pinned daemon identity. It must use a
temporary root and clean only resources carrying complete CI ownership labels.

The reproducible Level 2A VM bootstrap, read-only evidence collector and
machine-readable readiness report are specified in
`PHASE_2B_STAGE4C2B_LEVEL2A.md`. That harness is intentionally separate from
the mutation adapter and does not authorize Level 3.
