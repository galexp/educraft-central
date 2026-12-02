package fshelper

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCanonicalPlanHashStableAfterSigningAndJSONRoundTrip(t *testing.T) {
	r := Request{Version: 1, KeyID: "active", Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "prepare_school_directory", ProjectName: "educraft-school-alpha", DeploymentSlug: "alpha"}
	r.PlanHash = PlanHash(r)
	signed, err := Sign(r, []byte("test-key"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(signed)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Request
	if err = json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.PlanHash != PlanHash(decoded) {
		t.Fatalf("plan hash changed across JSON transport: sent=%s computed=%s", decoded.PlanHash, PlanHash(decoded))
	}
}
