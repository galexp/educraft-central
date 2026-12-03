# Stage 4C.2B Level 2A — Disposable Ubuntu VM Harness

This harness prepares and verifies a disposable Ubuntu 24.04 VM. It does not
provision school resources, start Docker, connect to the production VPS, or
enable any apply mode.

## Boundary and readiness

The GitHub-hosted runner is not treated as Level 2 evidence: it already has a
rootful Docker daemon and a privileged runner account. Level 2A therefore
requires a separately created disposable Ubuntu VM (or an ephemeral isolated
runner) and an explicit marker file. A normal runner daemon is never a
fallback.

Level 2 requires independent evidence for the marker, verifier and daemon
UID/GID, PID/command, Unix socket, canonical data/runtime roots, process
namespaces and the Docker daemon identity returned by fixed read-only
`/_ping`, `/version` and `/info` requests. The report also records the
protected-resource firewall probe as `unverified` until a separately reviewed
disposable-VM probe is supplied. The harness therefore cannot report Level 2
ready without that probe.

## Privileged bootstrap

On a newly created Ubuntu 24.04 VM, review the script and run manually as root:

```sh
DISPOSABLE_VM_APPROVAL=I_UNDERSTAND_DISPOSABLE_VM \
  sh host-executor/scripts/rootless-vm-bootstrap.sh
```

Before this command, the VM orchestrator or operator must create the separate
root-owned mode-0400 file `/run/educraft360-disposable-vm.attestation` with
the exact contents `EDUCRAFT360_DISPOSABLE_VM_ATTESTED_V1`. The bootstrap
script cannot create or replace this attestation. It refuses to proceed when
the attestation, data root or marker directory already exists, so it cannot
silently repurpose an existing host.

The script creates only the `educraft-level2` UID/GID 2901, subordinate ID
ranges, `/var/tmp/educraft360-level2`, `/run/user/2901/educraft360-level2`,
and a root-owned disposable marker. It removes the user from the Docker group
and masks any package-installed rootful Docker service/socket on the disposable
VM. It does not start `dockerd`, modify production paths, or touch a production
Docker socket. Review ownership and user-session setup before proceeding.

Start the rootless daemon manually as `educraft-level2`, with explicit
`--data-root=/var/tmp/educraft360-level2/data`,
`-H unix:///run/user/2901/educraft360-level2/docker.sock` and a PID file at
`/run/user/2901/educraft360-level2/dockerd.pid`. The command line must retain
these values so the evidence collector can bind the process to the verified
paths. Do not set `DOCKER_HOST` to a default value and do not use a Docker
context. Pin the daemon ID from the explicit socket only after verifying the
socket path and process identity; do not copy an ID from another daemon.

## Unprivileged verification

Copy `rootless-level2-config.example.json` to the VM, replace only the daemon
ID after the explicit read-only identity check, and run as UID/GID 2901:

```sh
env -u DOCKER_HOST -u DOCKER_CONTEXT \
  go run ./cmd/rootless-verify \
  -config /etc/educraft360-level2/config.json \
  -report /run/user/2901/educraft360-level2/readiness.json
```

The command uses only fixed read-only Docker API requests over the configured
Unix socket. It rejects root, socket aliases, unsafe ownership or permissions,
production paths, PID/command mismatches, namespace overlap and ambient Docker
configuration. It writes a bounded JSON report with `passed`, `failed` and
`unverified` checks and exits non-zero unless every required gate is satisfied.
It never creates, starts, stops or deletes Docker resources.

The collector is an evidence probe, not a privileged supervisor. PID-file,
`/proc` and path observations can still race with an operator replacing a
process or filesystem entry; the later restricted helper must open security-
critical paths descriptor-relatively and revalidate the connected socket.

Before treating the report as Level 2 evidence, independently record that:

- the VM is disposable and has no production credentials or routes;
- the verifier user cannot read `/var/run/docker.sock` or join the Docker group;
- the daemon's mount and network namespaces differ from the verifier's;
- rootless networking cannot reach protected host endpoints, as proven by a
  fixed, non-production firewall probe; and
- cleanup is limited to the exact marker-owned runtime/data paths.

If any item is unavailable, leave the report not ready. Do not weaken the
contract or substitute fixture observations.

## Cleanup

Stop the explicitly identified disposable daemon, verify its PID and socket
again, and remove only `/var/tmp/educraft360-level2` and
`/run/user/2901/educraft360-level2` after marker and ownership checks pass.
Never run recursive cleanup against an unverified path or a default Docker
root. No school resource cleanup is part of this harness.

Level 3 remains blocked until this report is independently reviewed and a
separate typed mutation adapter is approved.

## Commit gate versus deployment gate

**Gate A — source commit readiness.** This harness is inactive source code. No
application startup, package import, CI job or Docker-helper path invokes the
bootstrap script. The only CI coverage is unit/negative testing and Linux
cross-platform compilation. The bootstrap requires a manual shell invocation,
root, an out-of-band disposable-VM attestation and fresh fixed paths. The
report cannot become ready without real process, namespace and network
evidence.

**Gate B — real-environment deployment readiness.** This remains blocked. It
requires the dedicated disposable VM, independent daemon/socket/process
identity evidence and a successful protected-resource firewall probe. The
attestation and marker are authorization signals, not proof of VM isolation;
they must never substitute for hypervisor/runner identity and namespace
verification.
