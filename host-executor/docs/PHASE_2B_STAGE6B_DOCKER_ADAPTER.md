# Stage 6B — Typed Docker Engine adapter

The Stage 6B typed Docker request model is now reached through
`provisioner/internal/infra/host_executor_docker.go`. The Provisioner does not
contain a Docker Engine client or socket access. Docker Engine operations are
owned by the restricted Host Executor/Docker Helper boundary. The client is
deliberately not wired into the default process and refuses to construct
unless all three gates are supplied:

1. `EnableMutations=true` must be explicitly set;
2. a read-only Stage 6A coexistence preflight must pass; and
3. a signed-operation authorizer must approve each operation.

The Host Executor client accepts only typed requests derived from
`DeploymentSpec`, uses a pinned Host Executor Unix socket, disables proxies
and redirects, and never invokes Docker CLI, Compose or a Docker socket.

Supported operations are narrowly scoped to private-network creation, school
volume creation, application/web container creation, start, health inspection,
stop and recovery. Names, images, labels, network membership, mounts,
read-only root filesystems, no-new-privileges and resource limits are derived
from the validated deployment specification. Existing resources must carry the
matching school/project/plan labels; name-only adoption is rejected. Persistent
volumes are never deleted by this adapter.

Container environment is read only from the school deployment `.env` file,
which must be a private regular file containing the required Laravel and
database keys. The adapter never accepts environment values from a caller or
logs them. Credential rotation requires a separately authorized replacement
operation; an existing container is never silently overwritten during retry.

School containers join only the derived private network. The legacy shared
`educraft-docker_app-network` and the configured host routing identity are not
attached to containers. Host gateway and MySQL/Redis egress integration remain
separate blockers.

The adapter has not been enabled against any Docker daemon. The Linux fake
Unix-socket test verifies request shape and ownership behavior; it is not live
deployment evidence. Before enabling on the existing VPS, independently verify
the dedicated rootless daemon, host gateway, egress controls, credential
handoff, capacity and recovery procedures.

The Provisioner-side `HostExecutorDocker` client is the approved integration
boundary for future orchestration. It sends signed typed envelopes to the
Host Executor's restricted `/v1/docker/mutate` and `/v1/docker/inspect`
endpoints over the Host Executor Unix socket. The Host Executor rejects all
mutation requests unless a signed authorizer and injected restricted executor
are configured; the default service remains validation-only. The Provisioner
does not receive or open the Docker daemon socket.
