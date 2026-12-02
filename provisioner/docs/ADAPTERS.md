# Infrastructure adapter review

The adapters are source-level implementations and remain disabled by default.

## Filesystem

`SecureFilesystem` validates slugs, resolves paths beneath the configured root, rejects symlink deployment paths, creates mode `0750` directories, optionally assigns UID/GID 33, and requires a `.educraft-provisioner` marker before reconciling an existing deployment. It never removes persistent data.

## MySQL

`MySQLDatabase` validates identifiers, checks `INFORMATION_SCHEMA` and `mysql.user` before creating anything, creates a dedicated database/user, grants only that database, and returns the generated password to the caller. It never runs migrations or seeders and never logs the password.

## Docker

`ComposeDocker` invokes `docker compose` through `exec.CommandContext`, requires the exact bytes emitted by the trusted template, verifies the on-disk file has not changed, validates it before `up -d`, and does not use `--remove-orphans`. It enforces the reserved `educraft-school-` project namespace, non-empty exact immutable image/network allowlists, and rejects privileged, host-network, Docker-socket and published-port settings by construction. The command runner is injectable for tests.

The Docker adapter also canonicalizes existing path components, rejects symlinked parents, checks that deployment paths are owned by its effective UID, and requires the configured routing network to be explicitly approved. These checks protect the process-visible filesystem only; a future restricted host executor must still provide OS-level sandboxing, prevent privileged Docker access, and close the final validation/startup race with an isolated trusted staging directory.

Generated school Compose topology uses a private internal network for the application and a second external `educraft360-school-routing` network for the web container only. It intentionally does not attach schools to `educraft-docker_app-network`. Database/Redis access must be provided through a separately reviewed restricted connectivity mechanism; the provisioner does not grant broad production-network access.

## Nginx, TLS and health

`NginxProxy` writes only `<slug>.conf` under `PROVISIONER_NGINX_SCHOOL_CONFIG_DIR` (for example `/home/galexp/educraft360-shared/nginx-schools`). It never writes `default.conf` or `/etc/nginx/conf.d/educraft360-schools.conf`. It validates slugs, rejects traversal and symlink targets, stages files in the dedicated directory, uses both an in-process mutex and a cross-process lock file, validates/reloads Nginx, and restores the per-school previous file on failure. The orchestrator requires a certificate adapter to return existing absolute certificate/key paths before activating the HTTPS server block. The directory must be the host-side bind-mounted directory corresponding to `/etc/nginx/school-conf.d`; do not use a single bind-mounted file. `DisabledCertificates` intentionally refuses certificate issuance; `HTTPHealth` only performs HTTPS GET checks.

Manual recovery: stop the provisioner, inspect `<slug>.conf.previous`, restore it to `<slug>.conf` only after review, run the shared container's read-only syntax test, then reload Nginx using the operator-approved procedure. Never edit `default.conf` or the school loader as part of per-school recovery.

## Execution gate

`PROVISIONER_DRY_RUN` defaults to `true`. `PROVISIONER_APPLY_ENABLED` defaults to `false`; apply mode requires it to be explicitly `true`, a non-dry-run configuration, an absolute deployment root, allowed domains, Central credentials, and reviewed host adapters. The current command still refuses to start apply mode until the complete adapter composition is wired.

No adapter test connects to production. Tests use temporary directories, validation helpers, command-runner seams, or HTTP mocks.

## Host Executor Phase 2A

`HostExecutorClient` is a dry-run validation adapter. It uses an explicitly configured Unix socket (`PROVISIONER_HOST_EXECUTOR_SOCKET`) with a Unix-socket HTTP dialer, bounded dial/request timeouts, strict JSON decoding and request/idempotency identifiers. It locally validates the immutable `DeploymentSpec` first, then sends only the fixed `validate_deployment` schema; it never sends shell commands, Compose YAML or arbitrary paths. A missing or unavailable socket is an error. The adapter is not wired into the live worker or apply entry point, so dry-run mode cannot claim or execute Central jobs through it.

The future socket must be owned by the non-root host-executor service and mode-restricted (normally `0660`) with the Provisioner client identity explicitly authorized by the executor's UID/GID policy. A containerized Provisioner would need a narrowly scoped bind mount of only that socket plus matching group identity; Docker socket mounts, privileged mode and host filesystem mounts remain prohibited. Production integration is intentionally not configured.
