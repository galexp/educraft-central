# Docker-hosted Nginx command boundary (development patch)

These wrappers implement the command protocol used by `infra.NginxProxy` (`validate -t`, `reload -s reload`) for the existing `educraft_nginx` Docker container. They accept only the expected arguments and reload only after `nginx -t` succeeds. They do NOT grant the Provisioner Docker access, configure sudo, install services, or enable production apply mode.

**Security caveat:** Never add the Provisioner account to the Docker group or give it generic sudo access to `/usr/bin/docker`. Docker access is effectively root-equivalent. Deploy these commands behind an existing, narrowly scoped privileged Host Executor action or a dedicated restricted helper after reviewing its authentication, permissions, audit logging, and rollback behavior. As-is they are integration prototypes, NOT an authorization boundary.

The VPS Nginx container must mount the school config directory and the certificate live/archive roots, and include the school config glob. Ensure cert paths in generated Nginx config are container paths (e.g. `/etc/letsencrypt/live/<domain>/fullchain.pem`), not host paths. The existing `PROVISIONER_CERTIFICATE_DIRECTORY` may be a host path, so path translation needs explicit verification.

Suggested env values **after** safely installing wrappers in a privileged boundary:

```
PROVISIONER_NGINX_VALIDATE_COMMAND=/usr/local/libexec/educraft-nginx-validate
PROVISIONER_NGINX_RELOAD_COMMAND=/usr/local/libexec/educraft-nginx-reload
```

Run `bash deploy/ssl/test-wrappers.sh` on Mac; do not run the wrappers on production without the reviewed boundary.

**Still blocking production readiness:** trusted dynamic domain authorization, helper service deployment, cert-path translation, production Docker command authorization, dynamic renewal and end-to-end validation. Do not enable `PROVISIONER_APPLY_ENABLED` on this patch.
