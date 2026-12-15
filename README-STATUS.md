# EduCraft360 SSL integration — staging challenge adapter

This is a source patch, NOT production-ready automated SSL. It is based on the user's uploaded source archive of 2026-12-05.

Changes:
- Adds strict temporary Nginx HTTP-01 configuration installation and cleanup.
- Refuses to overwrite an existing challenge file; validates and reloads nginx and attempts cleanup after errors.
- Wires staging certificate lifecycle to the cert-helper daemon, requiring CERT_HELPER_NGINX_SCHOOL_DIR.

Apply from repository root on Mac: `tar -xzf ~/Downloads/educraft-ssl-nginx-staging-wiring.tar.gz`
Test: `cd host-executor && go test ./internal/certhelper ./cmd/cert-helper`

Security and production blockers:
- Privileged daemon service deployment and Linux socket ownership/permissions need verification.
- Cross-process issuance/renewal locking and renewal discovery are not implemented in this patch.
- Production Certbot is deliberately disabled.
- HTTPS activation, certificate lineage path mapping, and Provisioner apply adapters are incomplete.
- The school include directory must be writable by the helper and mounted into nginx; never enable this on the production VPS without Linux integration testing.
- Full Host Executor server tests were not run here because the Go module proxy was unreachable.

Do not merge to main or deploy to production.
