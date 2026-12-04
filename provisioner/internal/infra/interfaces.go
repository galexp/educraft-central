package infra

import "context"

// These interfaces are intentionally narrow. Production implementations must be
// injected explicitly; the default provisioner has no host privileges.
type Filesystem interface {
	Prepare(context.Context, string) error
	Read(context.Context, string) ([]byte, error)
	WriteAtomic(context.Context, string, []byte, uint32) error
}
type Database interface {
	PrepareDatabase(context.Context, string, string) (password string, err error)
}
type CredentialDatabase interface {
	PrepareDatabaseReference(context.Context, string, string, string, string, string) (CredentialResult, error)
}
type CredentialResult struct {
	SchoolID, DeploymentID, DatabaseName, Username, CredentialRef, State string
}
type Docker interface {
	ReconcileCompose(context.Context, DeploymentSpec, []byte) error
	Healthy(context.Context, DeploymentSpec) error
}
type StrictDocker interface {
	Docker
	ValidateSpec(DeploymentSpec) error
}
type Proxy interface {
	Validate(context.Context, []byte) error
	Activate(context.Context, string, []byte) error
	Rollback(context.Context, string) error
}
type Certificates interface {
	Ensure(context.Context, string) error
}

// CertificatePaths is implemented by certificate adapters that can tell the
// proxy exactly which files were provisioned. HTTPS activation is refused
// unless this contract is available; this prevents a config with an implicit
// or missing certificate from being published.
type CertificatePaths interface {
	Certificates
	Paths(string) (certFile string, keyFile string, err error)
}

// CertificateVerifier performs certificate checks in the privileged host context.
// The provisioner may run in a container where host certificate files do not
// exist. Verification must include chain/key readability and domain identity.
type CertificateVerifier interface {
	CertificatePaths
	Verify(context.Context, string, string, string) error
}

type Health interface {
	Check(context.Context, string) error
}

// CoexistencePreflight is a mandatory read-only gate for any future apply
// wiring. It must complete before filesystem, database, Docker or proxy
// mutations are attempted.
type CoexistencePreflight interface {
	Check(context.Context) error
}
