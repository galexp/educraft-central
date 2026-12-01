# Infrastructure adapter review

The adapters are source-level implementations and remain disabled by default.

## Filesystem

`SecureFilesystem` validates slugs, resolves paths beneath the configured root, rejects symlink deployment paths, creates mode `0750` directories, optionally assigns UID/GID 33, and requires a `.educraft-provisioner` marker before reconciling an existing deployment. It never removes persistent data.

## MySQL

`MySQLDatabase` validates identifiers, checks `INFORMATION_SCHEMA` and `mysql.user` before creating anything, creates a dedicated database/user, grants only that database, and returns the generated password to the caller. It never runs migrations or seeders and never logs the password.

## Docker

`ComposeDocker` invokes `docker compose` through `exec.CommandContext`, validates the generated Compose file before `up -d --remove-orphans`, and does not mount or recreate shared infrastructure. The command runner is injectable for tests.

## Nginx, TLS and health

`NginxProxy` writes only `<slug>.conf` under `PROVISIONER_NGINX_SCHOOL_CONFIG_DIR` (for example `/home/galexp/educraft360-shared/nginx-schools`). It never writes `default.conf` or `/etc/nginx/conf.d/educraft360-schools.conf`. It validates slugs, rejects traversal and symlink targets, stages files in the dedicated directory, uses both an in-process mutex and a cross-process lock file, validates/reloads Nginx, and restores the per-school previous file on failure. The directory must be the host-side bind-mounted directory corresponding to `/etc/nginx/school-conf.d`; do not use a single bind-mounted file. `DisabledCertificates` intentionally refuses certificate issuance; `HTTPHealth` only performs HTTPS GET checks.

Manual recovery: stop the provisioner, inspect `<slug>.conf.previous`, restore it to `<slug>.conf` only after review, run the shared container's read-only syntax test, then reload Nginx using the operator-approved procedure. Never edit `default.conf` or the school loader as part of per-school recovery.

## Execution gate

`PROVISIONER_DRY_RUN` defaults to `true`. `PROVISIONER_APPLY_ENABLED` defaults to `false`; apply mode requires it to be explicitly `true`, a non-dry-run configuration, an absolute deployment root, allowed domains, Central credentials, and reviewed host adapters. The current command still refuses to start apply mode until the complete adapter composition is wired.

No adapter test connects to production. Tests use temporary directories, validation helpers, command-runner seams, or HTTP mocks.
