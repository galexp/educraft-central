ALTER TABLE provisioning_requests
  ADD COLUMN IF NOT EXISTS claimed_by TEXT,
  ADD COLUMN IF NOT EXISTS lease_token_hash TEXT,
  ADD COLUMN IF NOT EXISTS lease_expires_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS attempt_count INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS last_heartbeat_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS last_error_code TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ;

CREATE UNIQUE INDEX IF NOT EXISTS provisioning_requests_lease_token_idx
  ON provisioning_requests(lease_token_hash) WHERE lease_token_hash IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS provisioning_requests_target_slug_idx
  ON provisioning_requests(deployment_target, lower(deployment_slug));
CREATE UNIQUE INDEX IF NOT EXISTS schools_domain_unique_idx
  ON schools(lower(trim(domain))) WHERE trim(domain) <> '';

CREATE TABLE IF NOT EXISTS provisioner_nonces (
  provisioner_id TEXT NOT NULL,
  nonce TEXT NOT NULL,
  seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY(provisioner_id, nonce)
);
CREATE INDEX IF NOT EXISTS provisioner_nonces_seen_idx ON provisioner_nonces(seen_at);

CREATE TABLE IF NOT EXISTS provisioning_steps (
  id UUID PRIMARY KEY,
  provisioning_id UUID NOT NULL REFERENCES provisioning_requests(id) ON DELETE CASCADE,
  step TEXT NOT NULL CHECK(step IN ('validated','database_prepared','configuration_generated','containers_started','routing_configured','health_verified','awaiting_installation')),
  status TEXT NOT NULL CHECK(status IN ('started','succeeded','failed')),
  message TEXT NOT NULL DEFAULT '',
  started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  completed_at TIMESTAMPTZ,
  UNIQUE(provisioning_id, step)
);
CREATE INDEX IF NOT EXISTS provisioning_steps_job_idx ON provisioning_steps(provisioning_id, started_at);
