package dockerhelper

import "fmt"

func ValidateResourceOwnership(expected, observed DockerResourceIdentity, allowPersistentRollback bool) error {
	if expected.Kind == "" || expected.Name == "" || expected.StableDeploymentID == "" || expected.SchoolSlug == "" || expected.ProjectName == "" || expected.PlanHash == "" {
		return fmt.Errorf("expected resource identity is incomplete")
	}
	if expected.Kind != observed.Kind || expected.Name != observed.Name || expected.StableDeploymentID != observed.StableDeploymentID || expected.SchoolSlug != observed.SchoolSlug || expected.ProjectName != observed.ProjectName || expected.PlanHash != observed.PlanHash || expected.OperationNonce != observed.OperationNonce {
		return fmt.Errorf("resource ownership mismatch")
	}
	if expected.Persistent != observed.Persistent {
		return fmt.Errorf("resource persistence mismatch")
	}
	if observed.Persistent && !allowPersistentRollback {
		return fmt.Errorf("persistent resource rollback is not allowed")
	}
	return nil
}

// ValidatePersistentResourceOwnership intentionally does not bind a durable
// volume to one operation nonce. The school, project, resource identity and
// resource kind/name and persistence remain stable ownership evidence; plan
// hash and nonce identify a deployment transaction, not the lifetime of the
// school's data. A future migration must make an explicit, separately
// authorized decision before changing its contents.
func ValidatePersistentResourceOwnership(expected, observed DockerResourceIdentity) error {
	if expected.Kind == "" || expected.Name == "" || expected.StableDeploymentID == "" || expected.SchoolSlug == "" || expected.ProjectName == "" || expected.PlanHash == "" {
		return fmt.Errorf("expected persistent resource identity is incomplete")
	}
	if !expected.Persistent || !observed.Persistent || expected.Kind != observed.Kind || expected.Name != observed.Name || expected.StableDeploymentID != observed.StableDeploymentID || expected.SchoolSlug != observed.SchoolSlug || expected.ProjectName != observed.ProjectName {
		return fmt.Errorf("persistent resource ownership mismatch")
	}
	return nil
}
