# Stage 6A — Existing VPS coexistence gate

The routine deployment target is the existing Hostinger Ubuntu VPS. The
existing rootful Docker daemon, `educraft_nginx`, MySQL, Redis, Central and
already-installed schools remain outside the school deployment boundary.

`rootless-vm-bootstrap.sh` is **not** a production setup script. It may mask or
restart an existing Docker service and must never be run on this VPS.

## Required school daemon boundary

Each school requires a dedicated unprivileged service identity, subordinate
UID/GID mappings, a private runtime directory, a private data root and an
explicit Unix socket. The socket and data root must not overlap production
Docker paths. `DOCKER_HOST`, `DOCKER_CONTEXT` and Docker CLI defaults are not
accepted as endpoint configuration.

The Provisioner uses only the typed `HostExecutorDocker` client, which sends
signed operation envelopes to the Host Executor Unix socket. It never opens a
Docker daemon socket. Docker Engine HTTP requests belong exclusively inside
the restricted Docker Helper. The school `RoutingNetwork` value remains a
host-gateway registration identity and is never attached to school containers.
The older `ComposeDocker` CLI adapter is not an approved production adapter.
Apply mode therefore remains disabled by default.

## Read-only preflight

`provisioner/internal/infra/preflight.go` provides
`RunCoexistencePreflight`. It checks, without starting Docker or binding ports:

- non-root service identity;
- explicit socket, data-root and runtime paths;
- production socket/root overlap;
- private ownership and permissions;
- ambient Docker environment variables;
- filesystem free-space reserve and CPU capacity;
- configured port occupancy from Linux kernel socket tables.

It always includes an explicit failed check for independently verified daemon
identity, namespaces and protected-resource egress. A report cannot claim
production readiness from configuration alone. `ReadOnlyCoexistencePreflight`
is available as the mandatory gate for future apply orchestration.

## Remaining activation blockers

Before the first school is provisioned on the VPS, an operator must establish
and independently verify the rootless daemon, its process/filesystem/network
isolation, gateway path, MySQL/Redis egress controls, credential handoff,
capacity reservation and recovery procedures. No existing production Docker
network may be reused for school containers, and production Nginx must remain
running while school routing is published through its dedicated include path.

The preflight is a safety gate, not proof of isolation. It does not access a
Docker socket, issue certificates, create databases, modify Nginx or execute
school deployment operations.
