# EduCraft360 Provisioner apply-mode wiring — review before deployment

This patch wires the worker to existing infrastructure adapters and adds fail-closed startup validation. Go tests pass locally. It does NOT mean production deployment is approved.

New required variables (in addition to existing config):
- PROVISIONER_HOST_EXECUTOR_SOCKET (authenticated Unix socket)
- PROVISIONER_CERT_HELPER_SOCKET (authenticated Unix socket)
- PROVISIONER_CERT_HELPER_KEY_ID
- PROVISIONER_CERT_HELPER_SIGNING_KEY (>=32 bytes; provision using protected environment file, never commit)
- PROVISIONER_CERTIFICATE_DIRECTORY (production host Certbot root)
- PROVISIONER_NGINX_VALIDATE_COMMAND and PROVISIONER_NGINX_RELOAD_COMMAND (must be actual trusted host commands; currently invoked with `-t` and `-s reload` respectively)
- PROVISIONER_FILESYSTEM_UID and PROVISIONER_FILESYSTEM_GID
- PROVISIONER_ROOTLESS_SOCKET, PROVISIONER_ROOTLESS_DATA_ROOT, PROVISIONER_ROOTLESS_RUNTIME_DIR
- PROVISIONER_ALLOWED_APP_IMAGES, PROVISIONER_ALLOWED_WEB_IMAGES (immutable image allowlists)

CAUTION: The existing NginxProxy expects direct host Nginx commands, while the VPS uses Nginx inside Docker. Therefore DO NOT enable apply mode until a vetted host-to-container Nginx command boundary is implemented. Likewise, certificate helper must have actual approved per-school authorisation, and production service/socket access needs security review. Preflight must pass. Do not merge to main or deploy yet.

Mac testing: `cd provisioner && go test ./... && cd .. && git diff --check`.
