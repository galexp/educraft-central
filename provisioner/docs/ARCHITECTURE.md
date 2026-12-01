# Secure school deployment architecture

Each deployment is identified by a validated slug and receives a reserved Compose project name:

```text
educraft-school-<slug>
```

The application container is attached only to an internal private network. The web container is attached to that private network and the external `educraft360-school-routing` network, with a stable `<project>-web` alias. No school service publishes host ports and no school is attached to the existing `educraft-docker_app-network` by default.

The initial database design uses a shared MySQL service with a dedicated database and restricted user per school. This has lower resource overhead than one MySQL container per school, but isolation depends on MySQL grants and the restricted provisioning account. A per-school database container provides stronger fault isolation at higher memory and operational cost and remains a deployment decision.

The application `.env` is written inside the managed deployment directory and referenced by Compose with `env_file`. Existing credentials are preserved on retries; incomplete managed environments fail closed. Migrations and seeders remain the responsibility of the school installer.

The executor validates generated Compose content and only accepts approved immutable images, project prefixes, network names, internal/private settings and resource limits. It does not accept user-supplied Compose YAML, shell commands, host mounts or arbitrary Docker operations. Apply mode remains disabled.

## Recovery

Central leases and the local deployment lock prevent concurrent work. A lost lease cancels the orchestration context. Persistent directories and databases are not deleted automatically. Nginx activation is limited to one `<slug>.conf` file under the dedicated school include directory; `.previous` is retained for manual recovery. Shared `default.conf` and the loader are never changed by the adapter.
