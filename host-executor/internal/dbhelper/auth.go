package dbhelper

import (
	"context"
	"github.com/techknights/educraft360-central/host-executor/internal/auth"
)

func Authorized(ctx context.Context, c Config) bool {
	return auth.AllowedWithPolicy(ctx, c.AllowedUIDs, c.AllowedGIDs, c.PeerPolicy)
}
