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
type Docker interface {
	ReconcileCompose(context.Context, string, []byte) error
	Healthy(context.Context, string) error
}
type Proxy interface {
	Validate(context.Context, []byte) error
	Activate(context.Context, string, []byte) error
	Rollback(context.Context, string) error
}
type Certificates interface {
	Ensure(context.Context, string) error
}
type Health interface {
	Check(context.Context, string) error
}
