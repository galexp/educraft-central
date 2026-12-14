ALTER TABLE provisioning_requests DROP CONSTRAINT IF EXISTS provisioning_requests_status_check;
ALTER TABLE provisioning_requests ADD CONSTRAINT provisioning_requests_status_check CHECK(status IN ('not_provisioned','pending_approval','approved','queued','provisioning','awaiting_installation','active','failed','suspended','manual_deployment'));
