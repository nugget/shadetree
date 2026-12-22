package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// CheckLogin rejects an application login that already has the database owner's
// privileges, uses an assumed role or has cluster administration powers.
// Call it before migration and before serving a provisioned archive.
func CheckLogin(ctx context.Context, db querier) error {
	var ok bool
	err := db.QueryRow(ctx, `SELECT current_user = session_user
		AND NOT pg_catalog.pg_has_role(d.datdba, 'USAGE')
		AND NOT (r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
		FROM pg_catalog.pg_database d, pg_catalog.pg_roles r
		WHERE d.datname = current_database() AND r.rolname = current_user`).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check application login: %w", Redact(err))
	}
	if !ok {
		return errors.New("use an application login without database ownership or administrative privileges")
	}
	return nil
}

// SetLocalOwner assumes the current database's owner until tx ends. Only
// migration and administrative transactions may use it. A separate owner
// must be a non-login role with no cluster administration privileges.
// PostgreSQL enforces SET membership. SESSION_USER remains the login that
// should receive the application's grants.
func SetLocalOwner(ctx context.Context, tx pgx.Tx) error {
	var owner string
	var current, limited bool
	err := tx.QueryRow(ctx, `SELECT r.rolname, r.rolname = current_user,
		NOT (r.rolcanlogin OR r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
		FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.oid = d.datdba
		WHERE d.datname = current_database()`).Scan(&owner, &current, &limited)
	if err != nil {
		return fmt.Errorf("identify database owner: %w", Redact(err))
	}
	if current {
		return nil
	}
	if !limited {
		return errors.New("expected a NOLOGIN database owner without cluster administration privileges")
	}
	// SET ROLE requires an identifier, not a value parameter.
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{owner}.Sanitize()); err != nil {
		return fmt.Errorf("assume database owner for this transaction: %w", Redact(err))
	}
	return nil
}
