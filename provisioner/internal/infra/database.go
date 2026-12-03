package infra

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/techknights/educraft360-central/provisioner/internal/security"
)

type MySQLDatabase struct{ DB *sql.DB }

func identifier(v string) (string, error) {
	if err := security.SQLIdentifier(v); err != nil {
		return "", err
	}
	return "`" + strings.ReplaceAll(v, "`", "``") + "`", nil
}
func (m MySQLDatabase) PrepareDatabase(ctx context.Context, name, user string) (string, error) {
	if m.DB == nil {
		return "", fmt.Errorf("mysql adapter is not configured")
	}
	db, err := identifier(name)
	if err != nil {
		return "", err
	}
	usr, err := identifier(user)
	if err != nil {
		return "", err
	}
	password, err := GenerateSecret(32)
	if err != nil {
		return "", err
	}
	var count int
	if err = m.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME=?", name).Scan(&count); err != nil {
		return "", err
	}
	if count != 0 {
		return "", fmt.Errorf("database already exists")
	}
	if err = m.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mysql.user WHERE User=?", user).Scan(&count); err != nil {
		return "", err
	}
	if count != 0 {
		return "", fmt.Errorf("database user already exists")
	}
	if _, err = m.DB.ExecContext(ctx, "CREATE DATABASE "+db); err != nil {
		return "", err
	}
	// MySQL does not accept placeholders for CREATE USER's IDENTIFIED BY
	// clause. GenerateSecret uses a restricted URL-safe alphabet and this
	// literal is never caller-controlled.
	quotedPassword := "'" + strings.ReplaceAll(password, "'", "''") + "'"
	if _, err = m.DB.ExecContext(ctx, "CREATE USER IF NOT EXISTS "+usr+"@'%' IDENTIFIED BY "+quotedPassword); err != nil {
		return "", err
	}
	const schoolPrivileges = "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, DROP, REFERENCES, CREATE TEMPORARY TABLES, LOCK TABLES, EXECUTE, CREATE VIEW, SHOW VIEW, TRIGGER, EVENT"
	if _, err = m.DB.ExecContext(ctx, "GRANT "+schoolPrivileges+" ON "+db+".* TO "+usr+"@'%' "); err != nil {
		return "", err
	}
	if _, err = m.DB.ExecContext(ctx, "FLUSH PRIVILEGES"); err != nil {
		return "", err
	}
	return password, nil
}
