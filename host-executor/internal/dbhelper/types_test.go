package dbhelper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{SigningKey: "test-only-key", KeyID: "active", ServiceUser: "db-helper", AllowedUIDs: map[uint32]bool{1: true}, PeerPolicy: "all", MaxConcurrent: 2, MaxPerMinute: 10}
}
func testRequest() Request {
	r := Request{Version: 1, Nonce: "nonce-1", IdempotencyKey: "idem-1", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "provision_school_database", SchoolSlug: "alpha-school", KeyID: "active"}
	r.DeploymentPlanHash = strings.Repeat("a", 64)
	r.PlanHash = PlanHash(r)
	return r
}

func TestSignedRequestCanonicalHashRoundTrip(t *testing.T) {
	c := testConfig()
	r, e := Sign(testRequest(), []byte(c.SigningKey))
	if e != nil {
		t.Fatal(e)
	}
	if e = Verify(r, c); e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(r)
	var decoded Request
	if e = json.Unmarshal(b, &decoded); e != nil {
		t.Fatal(e)
	}
	if e = Verify(decoded, c); e != nil {
		t.Fatal(e)
	}
}
func TestVerifyRejectsWrongOperationExpiryAndSlug(t *testing.T) {
	c := testConfig()
	cases := []func(*Request){func(r *Request) { r.AuthorizedOperation = "arbitrary_sql" }, func(r *Request) { r.ExpiresAt = time.Now().Add(-time.Minute) }, func(r *Request) { r.SchoolSlug = "alpha;drop" }}
	for _, mut := range cases {
		r := testRequest()
		mut(&r)
		r.PlanHash = PlanHash(r)
		r, _ = Sign(r, []byte(c.SigningKey))
		if Verify(r, c) == nil {
			t.Fatal("invalid request accepted")
		}
	}
}
func TestDerivedIdentifiersBoundMySQLNames(t *testing.T) {
	db, user, e := DerivedIdentifiers("alpha-school")
	if e != nil || db != "educraft_school_alpha-school" || user != "ec_alpha-school" {
		t.Fatalf("unexpected identifiers %q %q %v", db, user, e)
	}
	if _, _, e = DerivedIdentifiers("alpha_school"); e == nil {
		t.Fatal("underscore slug accepted")
	}
	if _, _, e = DerivedIdentifiers("a"); e != nil {
		t.Fatal(e)
	}
	max := "abcdefghijklmnopqrstuvwx"
	if len(max) != 24 {
		t.Fatal("test fixture length changed")
	}
	if _, user, e := DerivedIdentifiers(max); e != nil || len(user) > 32 {
		t.Fatalf("maximum slug rejected or username too long: %v", e)
	}
	if _, _, e := DerivedIdentifiers(max + "y"); e == nil {
		t.Fatal("overlength slug accepted")
	}
}

func TestOwnershipMarkerIsFixedLengthAndOperationBound(t *testing.T) {
	a := testRequest()
	b := a
	b.Nonce = "another-nonce"
	if len(ownershipMarker(a)) != 64 {
		t.Fatal("ownership marker is not a SHA-256 value")
	}
	if ownershipMarker(a) == ownershipMarker(b) {
		t.Fatal("ownership marker is not operation-bound")
	}
}

func TestCreateUserStatementUsesMySQL8LiteralOnlyForGeneratedPassword(t *testing.T) {
	statement, err := createUserStatement("ec_alpha", "safe_password-01")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(statement, "?") {
		t.Fatalf("unsupported placeholder remains: %s", statement)
	}
	if !strings.Contains(statement, "CREATE USER `ec_alpha`@'%' IDENTIFIED BY 'safe_password-01'") {
		t.Fatalf("unexpected statement: %s", statement)
	}
	if _, err = createUserStatement("ec_alpha", "bad' OR '1'='1"); err == nil {
		t.Fatal("unsafe password literal accepted")
	}
}

func TestFileHandoffWritesOpaqueSchoolBoundSecret(t *testing.T) {
	root := t.TempDir()
	h := FileHandoff{Root: root}
	ref, err := h.DeliverSchool("alpha-school", Credentials{DatabaseName: "educraft_school_alpha-school", Username: "ec_alpha-school", Password: "secret-value"})
	if err != nil || !strings.HasPrefix(ref, "credref-alpha-school-") {
		t.Fatalf("handoff: %q %v", ref, err)
	}
	p := filepath.Join(root, "alpha-school", "database.env")
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("secret permissions: %v %v", st, err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "DB_PASSWORD=secret-value") {
		t.Fatal("secret file missing password")
	}
	if _, err = h.DeliverSchool("alpha-school", Credentials{DatabaseName: "d", Username: "u", Password: "new"}); err == nil {
		t.Fatal("existing credential was overwritten")
	}
	if _, err = h.DeliverSchool("../other", Credentials{}); err == nil {
		t.Fatal("traversal accepted")
	}
}
