package dbhelper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreIdempotencyAndCorruptionFailClosed(t *testing.T) {
	d := t.TempDir()
	s := &store{path: filepath.Join(d, "state.json")}
	r := testRequest()
	if replay, e := s.begin(r); e != nil || replay {
		t.Fatalf("begin: replay=%v err=%v", replay, e)
	}
	if replay, e := s.begin(r); e != nil || !replay {
		t.Fatalf("same idempotent request was not replayed: %v %v", replay, e)
	}
	r2 := r
	r2.Nonce = "nonce-2"
	if replay, e := s.begin(r2); e != nil || !replay {
		t.Fatalf("idempotency replay: replay=%v err=%v", replay, e)
	}
	r2.PlanHash = "different"
	if _, e := s.begin(r2); e == nil {
		t.Fatal("conflicting idempotency accepted")
	}
	r3 := r
	r3.IdempotencyKey = "other-idem"
	if _, e := s.begin(r3); e == nil {
		t.Fatal("nonce replay across idempotency keys accepted")
	}
	if e := os.WriteFile(s.path, []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.recover(); e == nil {
		t.Fatal("corrupt state accepted")
	}
}
