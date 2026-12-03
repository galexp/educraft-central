package dbhelper

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	_ "github.com/go-sql-driver/mysql"
	"strings"
	"time"
)

const markerTable = "__educraft360_helper_marker"

var schoolPrivileges = "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, DROP, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, EXECUTE, CREATE VIEW, SHOW VIEW, TRIGGER, EVENT"

func ownershipMarker(r Request) string {
	h := sha256.Sum256([]byte("educraft360-db-helper/v1/ownership\n" + r.SchoolSlug + "\n" + r.Nonce))
	return hex.EncodeToString(h[:])
}

func randomPassword() (string, error) {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
func quoteIdentifier(v string) string { return "`" + strings.ReplaceAll(v, "`", "``") + "`" }

// MySQL does not accept parameter markers in CREATE USER's IDENTIFIED BY
// clause. This literal is used only for the helper-generated password, never
// for caller input. Keep the accepted alphabet deliberately narrow.
func quoteGeneratedPassword(password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("empty generated password")
	}
	for _, r := range password {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return "", fmt.Errorf("generated password contains unsafe characters")
		}
	}
	return "'" + password + "'", nil
}

func createUserStatement(user, password string) (string, error) {
	literal, err := quoteGeneratedPassword(password)
	if err != nil {
		return "", err
	}
	return "CREATE USER " + quoteIdentifier(user) + "@'%' IDENTIFIED BY " + literal, nil
}

// provision performs only the fixed school-scoped sequence. It deliberately
// does not drop anything: partial failures remain recoverable and require an
// explicit retry or operator decision.
func provision(ctx context.Context, db *sql.DB, r Request, rec *Record, handoff Handoff, progress func(*Record) error) error {
	dbName, user, e := DerivedIdentifiers(r.SchoolSlug)
	if e != nil {
		return e
	}
	if handoff == nil {
		return fmt.Errorf("credential handoff is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	marker := ownershipMarker(r)
	if rec != nil {
		rec.Marker = marker
	}
	var count int
	if e = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name=?", dbName).Scan(&count); e != nil {
		return e
	}
	createdDB := count == 0
	if !createdDB && (rec == nil || !rec.DatabaseCreated) {
		return fmt.Errorf("database exists without durable ownership record")
	}
	if createdDB {
		if _, e = db.ExecContext(ctx, "CREATE DATABASE "+quoteIdentifier(dbName)); e != nil {
			return e
		}
	}
	if e = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=? AND table_name=?", dbName, markerTable).Scan(&count); e != nil {
		return e
	}
	if !createdDB && count == 0 {
		return fmt.Errorf("database ownership conflict")
	}
	if count == 0 {
		if _, e = db.ExecContext(ctx, "CREATE TABLE "+quoteIdentifier(dbName)+"."+quoteIdentifier(markerTable)+" (marker VARCHAR(64) PRIMARY KEY) ENGINE=InnoDB"); e != nil {
			return e
		}
		if _, e = db.ExecContext(ctx, "INSERT INTO "+quoteIdentifier(dbName)+"."+quoteIdentifier(markerTable)+" (marker) VALUES (?)", marker); e != nil {
			return e
		}
	} else {
		var markerCount int
		if e = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quoteIdentifier(dbName)+"."+quoteIdentifier(markerTable)+" WHERE marker=?", marker).Scan(&markerCount); e != nil || markerCount != 1 {
			return fmt.Errorf("database ownership marker mismatch")
		}
	}
	if rec != nil {
		rec.DatabaseName = dbName
		rec.Username = user
		rec.DatabaseCreated = rec.DatabaseCreated || createdDB
		rec.State = "database_created"
	}
	if progress != nil {
		if e = progress(rec); e != nil {
			return e
		}
	}
	if e = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mysql.user WHERE User=? AND Host='%'", user).Scan(&count); e != nil {
		return e
	}
	if count > 0 && (rec == nil || !rec.UserCreated) {
		return fmt.Errorf("database user ownership conflict")
	}
	if count > 0 && rec != nil && rec.UserCreated {
		return fmt.Errorf("database user exists; credential recovery is required")
	}
	password, e := randomPassword()
	if e != nil {
		return e
	}
	if count == 0 {
		statement, se := createUserStatement(user, password)
		if se != nil {
			return se
		}
		if _, e = db.ExecContext(ctx, statement); e != nil {
			return e
		}
		if rec != nil {
			rec.UserCreated = true
		}
	}
	if progress != nil {
		if e = progress(rec); e != nil {
			return e
		}
	}
	if _, e = db.ExecContext(ctx, "GRANT "+schoolPrivileges+" ON "+quoteIdentifier(dbName)+".* TO "+quoteIdentifier(user)+"@'%' "); e != nil {
		return e
	}
	if rec != nil {
		rec.GrantsComplete = true
		rec.State = "grants_complete"
	}
	if progress != nil {
		if e = progress(rec); e != nil {
			return e
		}
	}
	if sh, ok := handoff.(SchoolHandoff); ok {
		ref, he := sh.DeliverSchool(r.SchoolSlug, Credentials{DatabaseName: dbName, Username: user, Password: password})
		if he != nil {
			return fmt.Errorf("credential handoff failed: %w", he)
		}
		if rec != nil {
			rec.CredentialRef = ref
		}
	} else if e = handoff.Deliver(Credentials{DatabaseName: dbName, Username: user, Password: password}); e != nil {
		return fmt.Errorf("credential handoff failed: %w", e)
	}
	return nil
}
