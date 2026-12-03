# Stage 5B.1 — Connectivity Contracts and Dry-Run Simulation

`internal/connectivity` contains pure typed contracts and an in-memory
simulation only. It has no HTTP server, Docker client, database driver, Redis
client, Nginx runner, shell execution or filesystem mutation.

The plan hash uses the domain-separated canonical JSON form
`educraft360-connectivity-plan/v1`. Operation nonce, idempotency key, expiry,
signature and key ID are envelope metadata and are excluded from the plan
identity. The ownership record's plan-hash field is validated against the
canonical hash but is excluded from the hash to avoid circularity.

`OperationEnvelope` uses a connectivity-specific HMAC domain and strict JSON
decoding. `VerifyEnvelope` requires an allowlisted simulation operation, school
identity equality, plan-hash equality, key ID, bounded expiry and constant-time
signature comparison. Durable replay persistence is intentionally not claimed
by the in-memory simulator; production integration must use the existing
durable state/audit helper boundary before any mutation is authorized.

The simulator serializes concurrent calls, rejects conflicting idempotency
keys, nonce reuse and endpoint address ownership conflicts, models recovery
required states and always returns `real_applied: false`. Persistent storage,
credential references and egress policies are represented by opaque metadata;
plaintext credentials and live network isolation are never simulated as proven.

Stage 5B.2 still requires a disposable Linux environment for real gateway,
firewall, rootless networking and two-school egress tests. Stage 5B.1 does not
authorize Stage 4C mutations, helper startup, production Nginx changes or
apply mode.

## Stage 5B.1B durable simulation integration

`DurableSimulator` in `internal/connectivity/durable.go` extends the simulation
only boundary with a disposable JSON state file, append-only audit file, a
process-shared lock and per-school `flock` locks. It is not a production
executor store and is not reachable through an HTTP endpoint. Both files must
be absolute paths in the same operator-owned, non-group/world-writable
directory; symlinks, hard links, unsafe permissions, unexpected ownership and
corrupt or structurally inconsistent state (including invalid lifecycle and
ownership records) fails closed. State replacement is written to a private temporary
file, synced, renamed and followed by a parent-directory sync. Audit appends
use `O_NOFOLLOW`/`O_CLOEXEC`, descriptor checks and a bounded 16 MiB log.

The global lock is acquired before the school lock in every operation, so
independent simulator processes cannot race idempotency, nonce, endpoint,
domain or egress ownership records. A persisted operation is not replayable
unless its matching audit event is present. If a process stops after state
rename but before audit append, the next retry converts the incomplete record
to `recovery_required` while retaining its nonce and idempotency history. If
persistence succeeds but audit commit fails, the caller receives an error and
the operation requires explicit recovery; it is never reported as an accepted
success. `Recover` changes only
the operation-owned simulated endpoint/egress records to `revoked`; it never
deletes persistent school data or adopts resources by name.

`Revoke` is the corresponding explicit active-state transition used by the
fake gateway/egress model. It requires the school-prefixed operation identity,
the persisted active state and the same global-then-school lock ordering;
repeated or cross-school revocation is rejected.

The simulator stores credential *references* only, never credential material.
The canonical plan hash remains independent of nonce, idempotency key, expiry,
signature and key ID. This durable layer does not claim to provide the
production Host Executor's complete audit/state protocol, Linux descriptor-
relative guarantees for every ancestor directory, real gateway isolation,
database/Redis enforcement or crash-proof multi-file transactions. Those remain
required integration work before any privileged connectivity operation.
