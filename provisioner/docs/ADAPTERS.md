# Infrastructure adapter review

The adapters are source-level implementations and remain disabled by default.

## Filesystem

`SecureFilesystem` validates slugs, resolves paths beneath the configured root, rejects symlink deployment paths, creates mode `0750` directories, optionally assigns UID/GID 33, and requires a `.educraft-provisioner` marker before reconciling an existing deployment. It never removes persistent data.

## MySQL

`MySQLDatabase` validates identifiers, checks `INFORMATION_SCHEMA` and `mysql.user` before creating anything, creates a dedicated database/user, grants only that database, and returns the generated password to the caller. It never runs migrations or seeders and never logs the password.

## Docker

`ComposeDocker` invokes `docker compose` through `exec.CommandContext`, validates the generated Compose file before `up -d --remove-orphans`, and does not mount or recreate shared infrastructure. The command runner is injectable for tests.

## Nginx, TLS and health

`NginxProxy` serializes activation, writes a temporary file, retains a previous configuration, validates before accepting it, and restores the previous file on validation failure. It must be configured with the actual shared-Nginx bind-mounted path before use. `DisabledCertificates` intentionally refuses certificate issuance; `HTTPHealth` only performs HTTPS GET checks.

## Execution gate

`PROVISIONER_DRY_RUN` defaults to `true`. `PROVISIONER_APPLY_ENABLED` defaults to `false`; apply mode requires it to be explicitly `true`, a non-dry-run configuration, an absolute deployment root, allowed domains, Central credentials, and reviewed host adapters. The current command still refuses to start apply mode until the complete adapter composition is wired.

No adapter test connects to production. Tests use temporary directories, validation helpers, command-runner seams, or HTTP mocks.
