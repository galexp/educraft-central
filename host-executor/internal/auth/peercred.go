package auth

import "context"

type Credentials struct {
	UID, GID     uint32
	GIDAvailable bool
}
type contextKey struct{}

func WithCredentials(ctx context.Context, c Credentials) context.Context {
	return context.WithValue(ctx, contextKey{}, c)
}
func CredentialsFromContext(ctx context.Context) (Credentials, bool) {
	c, ok := ctx.Value(contextKey{}).(Credentials)
	return c, ok
}

func Allowed(ctx context.Context, uids, gids map[uint32]bool) bool {
	return AllowedWithPolicy(ctx, uids, gids, "all")
}

// AllowedWithPolicy uses "all" by default: when both UID and GID lists are
// configured, both must match. "any" is an explicit opt-in policy.
func AllowedWithPolicy(ctx context.Context, uids, gids map[uint32]bool, policy string) bool {
	c, ok := CredentialsFromContext(ctx)
	if !ok {
		return false
	}
	uidConfigured, gidConfigured := len(uids) > 0, len(gids) > 0
	uidMatch, gidMatch := uids[c.UID], c.GIDAvailable && gids[c.GID]
	if policy == "any" {
		return (uidConfigured && uidMatch) || (gidConfigured && gidMatch)
	}
	if policy != "all" {
		return false
	}
	if uidConfigured && !uidMatch || gidConfigured && !gidMatch {
		return false
	}
	return uidConfigured || gidConfigured
}
