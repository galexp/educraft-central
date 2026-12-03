# EduCraft360 Phase 2B Stage 5A — Independent School Connectivity Architecture

Status: design only. No production service, Docker daemon, network, database,
certificate or credential is changed by this document.

## 1. Design decision and current incompatibility

Every school remains an independent deployment owned by its own rootless Docker
daemon, data root and private application network. The existing production
Docker daemon and `educraft_docker_app-network` are never shared with school
containers.

The current Provisioner template is not compatible with that boundary. It
models `web` as joining an external `educraft360-school-routing` Docker network
and emits an Nginx upstream using the web alias. An independently hosted
daemon cannot attach to a bridge owned by another daemon, and the existing
`educraft_nginx` cannot resolve a container alias in that daemon. The current
template/orchestrator must remain dry-run/design-only until a gateway endpoint
replaces this topology.

The Stage 5A target is:

```text
                         HTTPS :443
                              |
                     existing educraft_nginx
                  (unchanged container/config loader)
                              |
                  atomic route: domain -> loopback
                              |
       +----------------------+----------------------+
       |                                             |
 school gateway endpoint A                    school gateway endpoint B
  (host firewall + proxy)                    (host firewall + proxy)
       |                                             |
 dedicated daemon A                            dedicated daemon B
       |                                             |
  school-A private net                       school-B private net
   app <----> web                             app <----> web
       |                                             |
 fixed egress proxy                             fixed egress proxy
       |                                             |
 restricted MySQL/Redis destinations (no production app bridge membership)
```

The gateway is a host-level component, not a Docker bridge and not a shared
network between daemons. It binds only to explicitly reserved loopback
addresses/ports (IPv4 and IPv6 policy must be chosen explicitly), accepts only
the matching school route, and forwards to the school web endpoint through a
dedicated per-school transport. If a rootless runtime cannot safely publish a
loopback endpoint, a reviewed per-school host proxy or rootless port-forwarder
must provide that endpoint; no public container port is allowed.

## 2. Trust boundaries

```text
Central CMS --HTTPS/HMAC--> Provisioner (plan only)
                                  |
                         signed canonical operation
                                  v
                         Host Executor policy
                      /       |       |       \
                fs-helper db-helper docker-helper nginx/tls helpers
                      \       |       |       /
                   audited host gateway registration
                                  |
                          existing educraft_nginx
```

- Central may authorize a school operation and lease; it cannot provide shell,
  Compose, SQL, Nginx or arbitrary route data.
- Provisioner validates a `DeploymentSpec` and remains unable to claim or
  execute live work in dry-run mode.
- Host Executor verifies the signed envelope, plan hash, nonce, idempotency,
  peer identity, lease and durable operation state. It does not inherit Docker,
  MySQL or Nginx credentials.
- Each helper independently validates the same canonical plan hash and target
  ownership. A helper timeout is failure, never success.
- The gateway and Nginx helper are separate trust boundaries. A route is not
  active until the gateway proves the endpoint belongs to the school deployment
  and the Nginx include passes syntax and health checks.

## 3. Connectivity contracts

### 3.1 School web ingress

The future gateway accepts only:

```json
{
  "operation": "register_school_endpoint",
  "school_id": "school-uuid",
  "school_code": "SCHOOL-001",
  "deployment_id": "stable-deployment-id",
  "plan_hash": "sha256-hex",
  "endpoint_id": "opaque-stable-endpoint-id",
  "address_family": "ipv4",
  "loopback_address": "127.0.0.1",
  "port": 41001,
  "web_container_id": "docker-resource-id",
  "expires_at": "RFC3339",
  "nonce": "operation-nonce"
}
```

The helper derives the endpoint from the validated deployment and checks the
container ID, managed labels, immutable image digest, web health and exact
school identity before registration. Callers cannot select arbitrary bind
addresses, public ports, upstream hosts or Nginx directives. `127.0.0.1` and
`::1` are separate reservations; an unspecified `[::]` listener is prohibited.

The Nginx school include contains only a validated hostname and the gateway's
reserved loopback endpoint. It must not proxy directly to a Docker alias:

```nginx
server {
  listen 443 ssl;
  server_name school.example.com;
  ssl_certificate /approved/cert/path;
  ssl_certificate_key /approved/key/path;
  location / { proxy_pass http://127.0.0.1:41001; }
}
```

This is illustrative policy, not an activation-ready production file.

### 3.2 Database and Redis egress

School application containers join only their derived private network. They do
not join `educraft360-school-routing`, `educraft-docker_app-network`, or any
production application bridge. Database and Redis access uses a fixed,
authenticated egress proxy or host-side broker:

```text
school app private net -> per-school egress identity -> fixed proxy listener
                         -> allowlisted MySQL schema/user or Redis namespace
```

The proxy must authenticate the school deployment identity, allow only the
approved destination and port, and enforce per-school credentials/namespace.
Direct arbitrary host networking, DNS-based destination selection and caller
supplied connection strings are rejected. MySQL grants remain schema-specific;
Redis ACLs/namespaces must be independently reviewed. If an egress proxy is
not available, the deployment is not ready; adding the school to a shared
bridge is not an alternative.

## 4. Credential lifecycle and handoff

1. The restricted DB helper creates or reuses the school account only after
   signed authorization, ownership checks and idempotency reservation.
2. Credentials are delivered through an authenticated local helper channel or
   one-time file-descriptor/opaque-reference handoff to the filesystem helper.
   Plaintext never crosses Central, Provisioner, ordinary Host Executor API,
   Docker inspection responses or audit logs.
3. The filesystem helper writes the managed `.env`/secret file under the exact
   school directory with descriptor-relative atomic writes and restrictive
   ownership/mode. The Docker helper receives only an approved mount/reference,
   never a password in a plan.
4. Rotation is an explicit signed operation. It creates a new credential,
   verifies the school application can use it, then revokes the old credential
   within a bounded overlap window. Failed rotation preserves the last-known
   good credential.
5. Recovery returns an opaque handoff reference or requires operator-approved
   rotation. It never generates a silent replacement password for an existing
   account.

## 5. Persistent storage and backups

Each daemon has a distinct data root. Persistent school volumes are labeled with
stable school/deployment identity, resource ID, persistence class and ownership
record. Operation nonces and plan hashes identify an operation, not the lifetime
of a persistent volume. Rollback may remove only disposable resources created by
that operation; it never deletes a persistent volume, database or credential.

Backups use a school-scoped repository/key and restore only into a verified
school-owned target. A restore to another school, a shared path or an unverified
volume fails closed. Backup/restore is a separate reviewed operation with an
independent audit trail.

## 6. Domain ownership and TLS

- Central stores the approved school domain and school identity; the installer
  cannot substitute an administrator email or instance URL for public domain
  ownership.
- Domain activation requires an ownership challenge (DNS-01 preferred where
  HTTP routing is not already verified). HTTP-01 is permitted only after the
  gateway challenge path is independently tested.
- The TLS helper accepts only the Central-approved domain and certificate
  directory. Keys remain root-owned, mode `0600`, and are never returned to
  Central or logged.
- Renewal atomically stages certificate/key files, verifies hostname/expiry,
  runs Nginx syntax validation and reloads the existing Nginx process without
  recreating the container. Failure restores the previous certificate.
- A route is published only after certificate, gateway endpoint, web health and
  Nginx configuration all agree on the same stable deployment identity.

## 7. Signed connectivity operations

The future Host Executor operation envelope keeps existing domain separation,
canonical plan hashing, nonce, expiry, key ID, idempotency and durable audit
rules. Connectivity adds fixed operation names only:

| Operation | Effect | Forbidden inputs |
|---|---|---|
| `reserve_school_endpoint` | Reserve an unused loopback endpoint | Public bind address, arbitrary port, raw command |
| `register_school_endpoint` | Bind a verified web resource to the reservation | Container name alone, arbitrary upstream |
| `publish_school_route` | Stage/activate one school Nginx include | Raw Nginx config, loader/default config |
| `ensure_school_certificate` | Request/renew approved domain certificate | Arbitrary domain, key export |
| `prepare_school_egress` | Register fixed DB/Redis destination policy | Arbitrary host, port, DSN or SQL |
| `verify_school_connectivity` | Read-only endpoint/TLS/egress checks | Mutation or cleanup request |
| `revoke_school_connectivity` | Remove only the verified school route/endpoint | Unrelated route, recursive cleanup |

Every request carries stable `school_id`, `deployment_id`, `plan_hash`,
operation nonce, idempotency key and expiry. Helpers independently reject
wrong-school labels, conflicting ownership, stale leases, replayed nonces and
plan changes. Audit records contain hashes and resource IDs, never credentials,
private keys or raw configuration.

## 8. Failure, rollback and isolation rules

| Failure | Required behavior |
|---|---|
| Endpoint allocation collision | Keep existing reservation; choose no automatic alternate; return retryable conflict. |
| Web health failure | Do not publish route; preserve persistent data and mark operation incomplete. |
| Gateway registration failure | Nginx include remains unpublished; rollback only the new reservation. |
| Nginx syntax/reload failure | Restore the prior per-school include, revalidate and reload; never touch `default.conf` or loader. |
| Certificate issuance/renewal failure | Keep prior valid certificate and route; do not expose a partial key/cert pair. |
| Egress policy failure | Keep application isolated and unconnected; do not join a shared production network. |
| Lease loss or helper timeout | Stop future steps, persist failed/incomplete state and require recovery. |
| Cross-school ownership mismatch | Fail closed; never adopt, rename or delete the resource. |
| Central/gateway outage | Existing route follows an explicit cached policy/expiry; no new route is published without current authorization. |

Retries are scoped to `(school_id, operation, plan_hash, idempotency_key)` and
reuse stable endpoint/resource identity only after complete ownership checks.

## 9. Threat model

| Threat | Controls | Verification gate |
|---|---|---|
| Independent daemons accidentally share a bridge | Private per-school network; host gateway only | Network namespace and membership inspection |
| Host/public port exposure | Loopback-only reserved endpoints; IPv4/IPv6 firewall policy | Socket/listener and firewall tests |
| Unauthorized route takeover | Stable deployment labels, endpoint ID and per-school lock | Conflicting-owner and replay tests |
| Nginx config overwrite | Dedicated school include directory; atomic per-school file | Path, syntax, rollback tests |
| Certificate/key disclosure | TLS helper boundary, mode/owner checks, no logs | Secret scanning and permission tests |
| Cross-school DB/Redis access | Fixed egress destinations, DB grants and Redis ACLs | Two-school isolation tests |
| Credential replay/replacement | Durable handoff references and explicit rotation | Retry, crash and rotation tests |
| Gateway compromise | No Docker production socket; narrow route table; firewall | Broker threat review and namespace tests |
| Persistent data deletion | Persistent labels and non-destructive rollback | Failure/recovery/restore tests |

## 10. Implementation sequence and gates

### Stage 5A.1 — contracts and simulation

- Freeze endpoint, route, certificate and egress typed schemas.
- Add canonical test vectors and fake gateway/egress APIs.
- Simulate allocation collisions, replay, ownership conflicts, rollback and
  two-school isolation.
- Keep all Docker, Nginx, TLS and database mutation adapters disabled.

### Stage 5A.2 — disposable connectivity harness

- On an isolated Linux VM, test loopback endpoint allocation and IPv4/IPv6
  firewall behavior using disposable services only.
- Test web-to-gateway and gateway-to-Nginx routing without production Nginx.
- Test restricted DB/Redis proxies with disposable credentials and two schools.
- Require a machine-readable report; missing evidence is failure/unverified.

### Stage 5A.3 — reviewed helper integration

- Connect signed Host Executor operations to separate gateway, TLS and egress
  helpers over private Unix sockets.
- Add durable operation records, audit and crash recovery.
- Obtain independent security review before any real VPS connectivity.

### Production gate

Production remains blocked until the existing Nginx bind mounts, certificate
paths, firewall, gateway placement, MySQL/Redis proxy, backup policy and helper
identities are read-only discovered and approved. The existing production
containers (`educraft_nginx`, MySQL, Redis and Central) must remain running and
unmodified during all earlier stages.

## 11. Outstanding decisions

| Decision | Recommended choice | Blocks |
|---|---|---|
| Gateway transport | Host-level loopback proxy per school | 5A.2 and production |
| IPv6 | Disable explicitly or reserve/firewall `::1` separately | 5A.2 |
| Rootless publish mechanism | Reviewed rootless port-forwarder or host proxy | 5A.2 |
| MySQL/Redis egress | School-aware fixed-destination proxies | 5A.2 and production |
| Domain challenge | DNS-01 unless gateway HTTP-01 is proven | TLS activation |
| Credential handoff | Authenticated opaque-reference/local FD protocol | Any live deployment |
| Persistent backup | Per-school encrypted repository/key | Production |
| Nginx activation authority | Dedicated helper with existing-container reload only | Production |
| Offline/outage policy | Explicit route and subscription expiry window | Production |

No decision in this document authorizes Docker mutations, production network
membership, Nginx reloads, certificate issuance or apply mode.

## 12. Final security review and contradiction resolution

### Findings

| Severity | Finding | Resolution/status |
|---|---|---|
| High | The existing `provisioner/internal/infra/compose.go` puts `web` on external `educraft360-school-routing` and uses a Docker alias as an Nginx upstream. Independent daemons cannot share that bridge or Docker DNS. | Resolved architecturally: the template is legacy and must not be executed for Stage 5A. A future runtime plan removes routing-network membership and publishes only a verified host-gateway endpoint. |
| High | A loopback address in a container namespace is not automatically host loopback. | Resolved: endpoint registration must verify the actual host-side forwarding/listener and namespace path; no route is accepted from a container address alone. |
| High | A gateway route or port reservation alone could be retargeted to another school. | Resolved: route records bind stable school/deployment IDs, endpoint ID, container/resource ID, plan hash, address family, port and expiry; ownership is rechecked before every publication and health check. |
| High | Shared MySQL/Redis infrastructure cannot provide school isolation solely through network reachability. | Resolved as a production dependency: fixed-destination authenticated proxies plus database grants/Redis ACLs are mandatory. Direct shared-bridge access is forbidden. |
| Medium | Nginx/TLS activation and rollback require privileged host operations not implemented by the repository. | Explicitly blocked behind separate helpers, atomic per-school files, syntax validation and independent review. |
| Medium | Rootless port forwarding, IPv6 exposure, firewall behavior and host-to-container routing are not proven by current tests. | Explicitly deferred to disposable Linux integration; missing evidence remains a failed/unverified gate. |
| Low | Current operation interfaces still describe generic `Proxy`/`Certificates` capabilities. | They remain injectable design interfaces only; Stage 5B must replace them with typed, signed connectivity contracts before any live implementation. |

### Enforced compatibility rules

1. `educraft360-school-routing` is now an identity for the future gateway
   policy, not a network attachment for an independently managed daemon.
2. `educraft-docker_app-network` is prohibited without exception.
3. The current Compose template is not a Stage 5A runtime artifact. It may be
   rendered only in dry-run tests until a revised typed plan maps web ingress
   to the gateway endpoint and keeps both containers on the private network.
4. Existing `educraft_nginx`, MySQL, Redis and Central containers remain
   unchanged. No Stage 5A step may reload, recreate or join them to a school
   daemon network.
5. Nginx must route by an approved exact hostname and an owned gateway endpoint;
   unvalidated Host headers, arbitrary upstream URLs, wildcard routes, DNS
   rebinding and user-controlled proxy targets are rejected.

## 13. Stage 5B dependency-ordered scope

### 5B.1 — Pure contracts and simulation (implementable now)

- Define typed endpoint reservation, route registration, certificate reference,
  egress policy and connectivity-verification schemas.
- Reuse Stage 1–4 canonical plan hash, envelope domain separation, key IDs,
  nonce, expiry, durable idempotency, audit and per-school locks.
- Add strict JSON decoding, bounded payloads and fixed operation allowlists.
- Implement fake gateway, fake Nginx, fake TLS and fake egress adapters.
- Test cross-school routing, endpoint collisions, stale ownership, replay,
  rollback and persistent-data protection without Docker or host writes.

### 5B.2 — Disposable Linux connectivity tests (requires infrastructure)

- Use the verified Level 2 rootless environment, not the GitHub runner default
  daemon and not the production VPS.
- Test real rootless web-to-gateway forwarding, IPv4/IPv6 binding policy,
  listener collision, namespace boundaries and firewall denial.
- Test a disposable MySQL 8.4 and Redis pair with two schools, fixed egress
  destinations, cross-school denial and credential rotation.
- Test Nginx-like route publication in a disposable proxy, including syntax
  failure and atomic rollback.
- Fail the job when the daemon, gateway, firewall, egress or namespace
  prerequisite is missing; never silently skip or fall back.

### 5B.3 — Helper integration (review gate)

- Implement separate private Unix-socket gateway, TLS and egress helpers.
- Require peer credentials, signed operation envelopes and independent local
  authorization at every helper.
- Add crash recovery, audit-failure handling, route expiry and operator
  recovery procedures.
- Conduct an independent security review before any production connectivity.

### 5B.4 — Production readiness (blocked)

Requires read-only VPS discovery and approval of host-gateway placement,
Nginx bind mounts/loader, firewall rules, certificate storage, MySQL/Redis proxy
destinations, backup/restore, service identities and outage policy. It also
requires Level 2 rootless evidence and a reviewed restricted mutation adapter.
No production apply setting may change before every gate is signed off.

## 14. Verification matrix

| Capability | Pure simulation | Disposable Linux | Production |
|---|---:|---:|---:|
| Typed route/endpoint contracts | Yes | Required | Required |
| Cross-school route ownership | Yes | Required | Required |
| Host loopback forwarding | No | Required | Required |
| IPv4/IPv6/firewall isolation | No | Required | Required |
| Existing Nginx integration | Fake only | Disposable proxy only | Blocked until discovery/review |
| MySQL/Redis egress isolation | Fake ACLs | Disposable services | Blocked until proxy review |
| TLS issuance/renewal | Fake certificate metadata | Disposable ACME test | Blocked |
| Persistent backup/restore | Model only | Disposable storage | Blocked |
| Docker mutation | Forbidden | Only after Level 2 and Stage 4C gates | Blocked |

## 15. Commit and deployment status

This document is architecture-only and is safe to review without accessing a
daemon or production service. Stage 5A is **commit-ready as documentation**
after `git diff --check` and document review. Stage 5B.1 may be implemented
without infrastructure. Stage 5B.2, all live helper integration and production
deployment remain blocked until the disposable Linux and independent security
gates above pass.
