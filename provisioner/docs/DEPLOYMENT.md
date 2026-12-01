# Provisioner disabled deployment

This package is prepared for an initial VPS deployment in inspection-only mode.

## Build

```sh
cd provisioner
docker build -t ghcr.io/galexp/educraft360-provisioner:dev .
```

The multi-stage image contains only the statically compiled binary. It has no Docker socket, host filesystem, database credentials, public port, privileged mode, or host PID access.

## Initial VPS deployment

Copy `.env.example` to a VPS-only environment file and set only the Central URL, provisioner identity/secret, and approved immutable image digests. Keep:

```env
PROVISIONER_DRY_RUN=true
PROVISIONER_APPLY_ENABLED=false
```

Do not invent values for the shared network, Nginx path, school configuration directory, MySQL container, Redis container, or certificate directory. Populate those only after read-only discovery. The Nginx school directory must be the host-side directory mounted to `/etc/nginx/school-conf.d`; never point the adapter at `default.conf` or the shared loader.

```sh
docker compose --env-file .env up -d --build
docker compose exec provisioner /app/provisioner inspect
docker compose exec provisioner /app/provisioner doctor
```

The container has no host Docker socket, so Docker and production filesystem checks are expected to report unavailable until a separately reviewed inspection mechanism is provided. The service cannot claim jobs in this mode.

## Inspection and readiness

```sh
docker compose run --rm provisioner inspect
docker compose run --rm provisioner doctor
```

`inspect` prints redacted JSON and never fails solely because prerequisites are missing. `doctor` returns a non-zero status when required configuration is incomplete. Neither command claims Central jobs or mutates infrastructure.

## Dry-run planning

```sh
docker compose run --rm provisioner --plan-file /path/to/job.json
```

Plan mode reads a local job-shaped JSON document and prints the intended deployment plan. It does not contact Central, create files, create databases, start containers, change Nginx, or issue certificates.

## Controlled disposable test

Use a separate VPS or isolated fixture with a disposable domain, database server, proxy and image digests. Confirm network and bind-mount topology first. Add narrowly scoped adapter access only after review. Enable apply mode only for that disposable environment and only with an explicit change approval.

## Rollback

To stop the disabled service:

```sh
docker compose down
```

This removes only the provisioner container and its Compose resources. Do not remove the named state volume unless its contents have been reviewed. Since the initial package has no host mounts or privileged access, it cannot alter school, Central, Nginx, MySQL, Redis, or certificate resources.

## Registry publishing

Build and push through the approved registry workflow. Do not put `PROVISIONER_SECRET` in the image, Dockerfile, Git repository, or registry build arguments. Inject it at runtime through the VPS secret-management process.
