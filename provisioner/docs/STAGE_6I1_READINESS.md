# Stage 6I.1 production deployment readiness

This repository contains the Central dashboard, leased Provisioner workflow and
typed Host Executor/helper contracts. Production apply remains disabled. The
`provisioner preflight` command is read-only and exits non-zero unless every
configuration and independent-host evidence gate passes.

| Area | Repository evidence | Local/CI status | First-deployment impact |
| --- | --- | --- | --- |
| Registration/auth/approval | Central API, role guards and `provisioning_requests` | Backend tests pass | Implemented |
| Queue/lease/steps/audit | Central lease endpoints and `provisioning_steps` | Backend tests pass | Implemented, requires live Central configuration |
| Dashboard/detail/progress | `/deployments`, `/deployments/:id`, detail/audit/configuration APIs | Next build passes | Implemented |
| Provisioner plan/policy | `internal/provision` and strict Docker policy | Unit tests available | Implemented, digest/image policy must be configured |
| Host Executor validation | Unix socket and signed typed validation contracts | Host Executor tests/CI | Partial; production socket identity must be observed |
| Docker mutation | Typed policy/simulation and disabled adapters | No production daemon access | **Blocks**; rootless daemon evidence and mutation approval missing |
| MySQL provisioning | Restricted helper and disposable MySQL tests | CI-only integration | **Blocks** until production `SHOW GRANTS` review |
| Credential delivery | Opaque-reference interfaces exist; production handoff is not wired end-to-end | No production secret transport | **Blocks** |
| Redis connectivity | Connectivity contracts/design exist | No production egress enforcement | **Blocks** |
| Gateway/Nginx/TLS | Nginx adapter and architecture contracts exist | No production gateway/TLS evidence | **Blocks** |
| Laravel installation/health | Installation policy and health interfaces exist | No end-to-end production installer evidence | **Blocks** |
| Capacity/backup/recovery | Read-only preflight checks and orchestrator recovery rules | Requires Ubuntu host evidence | **Blocks** |

## Preflight

Run `go run ./cmd/provisioner preflight`. Configuration is supplied through
`PROVISIONER_ROOTLESS_*`, `PREFLIGHT_*`, destination, gateway, certificate and
backup variables. Secrets are checked for presence only and never printed.
The command does not open Docker, MySQL or Redis, and a report cannot claim
readiness without the independent Linux rootless/namespace/egress evidence
check.

The existing production Docker daemon, Nginx container, MySQL, Redis and school
installations must not be restarted, reconfigured or joined by this workflow.
Production activation requires an operator-reviewed Ubuntu-host evidence report,
restricted helper service identities, a disposable first-school rehearsal,
backup confirmation and explicit change approval.
