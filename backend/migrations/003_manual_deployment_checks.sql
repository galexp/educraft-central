CREATE TABLE IF NOT EXISTS provisioning_manual_checks (
 provisioning_id UUID NOT NULL REFERENCES provisioning_requests(id) ON DELETE CASCADE,
 step TEXT NOT NULL CHECK(step IN ('setup','runtime','dns','gateway','https','tenant_mapping','database','storage','redis_queue','ai_credentials','isolation','installer','administrator_login','application_health','logs')),
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','completed','blocked')),
 notes TEXT NOT NULL DEFAULT '',
 verified_by UUID REFERENCES operators(id),
 verified_at TIMESTAMPTZ,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY(provisioning_id,step),
 CHECK ((status='completed' AND verified_by IS NOT NULL AND verified_at IS NOT NULL) OR (status<>'completed' AND verified_by IS NULL AND verified_at IS NULL))
);
CREATE INDEX IF NOT EXISTS idx_provisioning_manual_checks_step_status ON provisioning_manual_checks(provisioning_id,status);
