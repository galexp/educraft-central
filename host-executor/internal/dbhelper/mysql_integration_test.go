//go:build integration

package dbhelper

import (
	"context"
	"database/sql"
	mysql "github.com/go-sql-driver/mysql"
	"os"
	"strings"
	"testing"
	"time"
)

type testHandoff struct{ got Credentials }

func (h *testHandoff) Deliver(c Credentials) error { h.got = c; return nil }

func TestMySQL8DisposableProvisioning(t *testing.T) {
	dsn := os.Getenv("DB_HELPER_TEST_DSN")
	if dsn == "" {
		t.Fatal("DB_HELPER_TEST_DSN is required for the MySQL integration test")
	}
	db, e := sql.Open("mysql", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if e = db.Ping(); e != nil {
		t.Fatal(e)
	}
	slug := "ci-" + strings.ToLower(time.Now().UTC().Format("150405.000000"))
	slug = strings.ReplaceAll(slug, ".", "")
	r := Request{Version: 1, Nonce: "integration-nonce", IdempotencyKey: "integration-idem", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "provision_school_database", SchoolSlug: slug, DeploymentPlanHash: strings.Repeat("a", 64), KeyID: "active"}
	h := &testHandoff{}
	rec := &Record{SchoolSlug: slug, PlanHash: PlanHash(r), Nonce: r.Nonce}
	if e = provision(context.Background(), db, r, rec, h, nil); e != nil {
		t.Fatal(e)
	}
	if h.got.Password == "" {
		t.Fatal("credential was not handed off")
	}
	dbName, user, _ := DerivedIdentifiers(slug)
	var n int
	if e = db.QueryRow("SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name=?", dbName).Scan(&n); e != nil || n != 1 {
		t.Fatalf("schema not created: %v count=%d", e, n)
	}
	rows, e := db.Query("SHOW GRANTS FOR " + quoteIdentifier(user) + "@'%'")
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	var grantLines []string
	for rows.Next() {
		var grants string
		if e = rows.Scan(&grants); e != nil {
			t.Fatal(e)
		}
		grantLines = append(grantLines, grants)
	}
	if e = validateSchoolGrants(grantLines, dbName, user); e != nil {
		t.Fatalf("grant validation: %v (%v)", e, grantLines)
	}
	var grantedDB string
	if e = db.QueryRow("SELECT Db FROM mysql.db WHERE User=? LIMIT 1", user).Scan(&grantedDB); e != nil {
		t.Fatal(e)
	}
	if grantedDB != dbName {
		t.Fatalf("school user has unexpected schema grant: %s", grantedDB)
	}
	otherDB := "educraft_unrelated_ci"
	if _, e = db.Exec("CREATE DATABASE IF NOT EXISTS " + quoteIdentifier(otherDB)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE IF NOT EXISTS " + quoteIdentifier(otherDB) + ".secret_ci (value INT)"); e != nil {
		t.Fatal(e)
	}
	adminCfg, e := mysql.ParseDSN(dsn)
	if e != nil {
		t.Fatal(e)
	}
	adminCfg.User, adminCfg.Passwd, adminCfg.DBName = h.got.Username, h.got.Password, dbName
	schoolDB, e := sql.Open("mysql", adminCfg.FormatDSN())
	if e != nil {
		t.Fatal(e)
	}
	defer schoolDB.Close()
	if e = schoolDB.Ping(); e != nil {
		t.Fatal(e)
	}
	if _, e = schoolDB.Exec("SELECT 1"); e != nil {
		t.Fatal(e)
	}
	if _, e = schoolDB.Exec("SELECT 1 FROM " + quoteIdentifier(otherDB) + ".secret_ci"); e == nil {
		t.Fatal("school user accessed unrelated schema")
	}
	dbs, e := schoolDB.Query("SHOW DATABASES")
	if e != nil {
		t.Fatal(e)
	}
	defer dbs.Close()
	for dbs.Next() {
		var visible string
		if e = dbs.Scan(&visible); e != nil {
			t.Fatal(e)
		}
		if visible == otherDB {
			t.Fatal("school user enumerated unrelated schema")
		}
	}
	// Provision a second independent school and prove the first user cannot
	// read it. Both schemas are disposable because the CI MySQL service is
	// recreated for every job.
	slug2 := "ci-two-" + strings.ToLower(time.Now().UTC().Format("150405.000000"))
	slug2 = strings.ReplaceAll(slug2, ".", "")
	r2 := Request{Version: 1, Nonce: "integration-nonce-two", IdempotencyKey: "integration-idem-two", ExpiresAt: time.Now().UTC().Add(time.Minute), AuthorizedOperation: "provision_school_database", SchoolSlug: slug2, DeploymentPlanHash: strings.Repeat("b", 64), KeyID: "active"}
	h2 := &testHandoff{}
	rec2 := &Record{SchoolSlug: slug2, PlanHash: PlanHash(r2), Nonce: r2.Nonce}
	if e = provision(context.Background(), db, r2, rec2, h2, nil); e != nil {
		t.Fatal(e)
	}
	dbName2, _, _ := DerivedIdentifiers(slug2)
	if _, e = schoolDB.Exec("SELECT 1 FROM " + quoteIdentifier(dbName2) + "." + quoteIdentifier(markerTable)); e == nil {
		t.Fatal("first school user accessed second school schema")
	}
	oldPassword := h.got.Password
	if e = provision(context.Background(), db, r, rec, h, nil); e == nil {
		t.Fatal("retry adopted existing user")
	}
	if h.got.Password != oldPassword {
		t.Fatal("retry changed the handed-off password")
	}
}
