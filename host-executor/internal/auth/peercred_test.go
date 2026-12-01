package auth

import (
	"context"
	"testing"
)

func TestAllowedPolicy(t *testing.T) {
	ctx := WithCredentials(context.Background(), Credentials{UID: 10, GID: 20, GIDAvailable: true})
	if !AllowedWithPolicy(ctx, map[uint32]bool{10: true}, map[uint32]bool{20: true}, "all") {
		t.Fatal("matching UID and GID denied")
	}
	if AllowedWithPolicy(ctx, map[uint32]bool{10: true}, map[uint32]bool{21: true}, "all") {
		t.Fatal("mismatched GID accepted under all policy")
	}
	if AllowedWithPolicy(ctx, map[uint32]bool{11: true}, map[uint32]bool{20: true}, "all") {
		t.Fatal("mismatched UID accepted under all policy")
	}
	if !AllowedWithPolicy(ctx, map[uint32]bool{11: true}, map[uint32]bool{20: true}, "any") {
		t.Fatal("matching GID denied under explicit any policy")
	}
	if AllowedWithPolicy(ctx, map[uint32]bool{10: true}, map[uint32]bool{21: true}, "bogus") {
		t.Fatal("unknown policy accepted")
	}
	noGID := WithCredentials(context.Background(), Credentials{UID: 10})
	if AllowedWithPolicy(noGID, nil, map[uint32]bool{20: true}, "all") {
		t.Fatal("unavailable peer GID accepted")
	}
}
