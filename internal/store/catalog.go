package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// DirectoryEntry supplies a label for an ID in work history. Keep inactive
// names visible for earlier jobs. Only active entries accept new links.
type DirectoryEntry struct {
	ID       pgtype.UUID `json:"id"`
	Name     string      `json:"name"`
	Inactive bool        `json:"inactive"`
}

// Technicians lists participant accounts by display name (falling back to
// username) and ID. Disabled accounts remain identifiable in older work.
func Technicians(ctx context.Context, db *pgxpool.Pool) ([]DirectoryEntry, error) {
	return directory(ctx, db, `SELECT id,name,inactive FROM public.technicians ORDER BY name COLLATE "C",id`)
}

func directory(ctx context.Context, db *pgxpool.Pool, query string) ([]DirectoryEntry, error) {
	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DirectoryEntry, error) {
		var e DirectoryEntry
		err := row.Scan(&e.ID, &e.Name, &e.Inactive)
		return e, err
	})
	return entries, recordError(err)
}

// Catalog manages the site's shared service or workshop definitions.
// Use [Services] or [Workshops] to obtain the corresponding catalog.
type Catalog[T work.Service | work.Workshop] struct {
	path, table, alias, columns, insert, update string
	dest                                        func(*T) []any
	args                                        func(pgtype.UUID, T) []any
	name                                        func(T) string
}

// Services returns the catalog of work the site tracks.
func Services() Catalog[work.Service] {
	return Catalog[work.Service]{"POST /api/v1/services", "public.services", "s", serviceColumns, serviceInsert, serviceUpdate,
		serviceDest, serviceArgs, func(v work.Service) string { return v.Name }}
}

// Workshops returns the catalog of external providers.
func Workshops() Catalog[work.Workshop] {
	return Catalog[work.Workshop]{"POST /api/v1/workshops", "public.workshops", "w", workshopColumns, workshopInsert, workshopUpdate,
		workshopDest, workshopArgs, func(v work.Workshop) string { return v.Name }}
}

// List returns the directory including retired names, ordered by name and ID.
func (c Catalog[T]) List(ctx context.Context, db *pgxpool.Pool) ([]DirectoryEntry, error) {
	return directory(ctx, db, "SELECT id,name,deleted IS NOT NULL FROM "+c.table+` ORDER BY name COLLATE "C",id`)
}

// Create adds a named definition. A retry with the same actor, key and
// input returns the original ID even if the definition has since retired.
func (c Catalog[T]) Create(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v T) (pgtype.UUID, error) {
	if strings.TrimSpace(c.name(v)) == "" {
		return pgtype.UUID{}, validation.Error("supply a nonblank name")
	}
	return database.CreateRecord(ctx, db, actor, key, c.path, v, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, c.insert, c.args(id, v)...)
		return recordError(err)
	})
}

// Get returns an active definition and the version required for edits.
func (c Catalog[T]) Get(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (T, string, error) {
	return c.read(ctx, db, id, false)
}

func (c Catalog[T]) read(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (T, string, error) {
	query := "SELECT " + c.columns + " FROM " + c.table + " " + c.alias + " WHERE id=$1 AND deleted IS NULL"
	if lock {
		query += " FOR UPDATE"
	}
	var v T
	if err := db.QueryRow(ctx, query, id).Scan(c.dest(&v)...); err != nil {
		return v, "", recordError(err)
	}
	version, err := recordVersion(id, v)
	return v, version, err
}

// Replace corrects the name or description at the version from [Catalog.Get].
// All uses continue to refer to this ID.
func (c Catalog[T]) Replace(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v T) error {
	if strings.TrimSpace(c.name(v)) == "" {
		return validation.Error("supply a nonblank name")
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := c.read(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		_, err = tx.Exec(ctx, c.update, c.args(id, v)...)
		return recordError(err)
	})
}

// Retire prevents new uses at the version from [Catalog.Get]. Earlier links
// and credits remain visible, including the name in [Catalog.List].
func (c Catalog[T]) Retire(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, c.read, "UPDATE "+c.table+" SET deleted=now() WHERE id=$1")
}

func checkWorkshop(ctx context.Context, tx pgx.Tx, old, next *pgtype.UUID) error {
	if next == nil || sameID(old, next) {
		return nil
	}
	var found int
	return recordError(tx.QueryRow(ctx, "SELECT 1 FROM public.workshops WHERE id=$1 AND deleted IS NULL FOR SHARE", next).Scan(&found))
}
