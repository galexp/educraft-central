# EduCraft360 SSL integration — development checkpoint

This bundle consolidates existing challenge configuration, validation, request signing, nonce replay protection, and adds the signed Unix-socket certificate request forwarder and receiver.

**NOT production ready. DO NOT deploy or enable the /v1/certificates/issue endpoint yet.**

Completed in this bundle:
- Host Executor `/v1/certificates/validate` and `/v1/certificates/issue` routes, gated by configured Unix socket and signing key.
- Signed, scoped requests with random nonces.
- Receiver handler that verifies signature, school domain, and persistent one-time nonce before calling its issuer.
- Existing staging-only Certbot service; no production issuance.
- Challenge Nginx configuration renderer (does not install/reload).

Still required before deployment:
- Privileged helper service entrypoint, Unix socket ownership/peer permission hardening, and secure installation.
- Trusted school-domain allowlist sourced independently at the privileged receiver, not from caller input.
- Atomic temporary challenge Nginx installation, nginx -t, reload and rollback; coordinate with default-deny routes.
- Cross-process locking, DNS checks, cert validity verification, HTTPS activation and rollback.
- Dynamic renewal registration and deployment integration; idempotent retries.
- End-to-end staging validation on Ubuntu; full host-executor Go tests.

Tests run here: `go test ./internal/certhelper` PASS. Server/config tests could not run because this sandbox cannot download required Go modules. Run them on your Mac before considering further integration.

Apply only on your Mac feature branch. Files are relative to the repository root. This archive intentionally contains no production scripts or service configuration.
