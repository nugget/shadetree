package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/site"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// DirectoryEntry supplies a label for an ID in work history. Keep inactive
// names visible for earlier jobs. Only active entries accept new links.
// PictureURL is present only for enabled technicians with a profile picture.
type DirectoryEntry struct {
	ID         pgtype.UUID `json:"id"`
	Name       string      `json:"name"`
	Inactive   bool        `json:"inactive"`
	PictureURL string      `json:"picture_url,omitempty"`
}

// Technicians lists participant accounts by display name (falling back to
// username) and ID. Disabled accounts remain identifiable in older work.
func Technicians(ctx context.Context, db *pgxpool.Pool) ([]DirectoryEntry, error) {
	return directory(ctx, db, `SELECT id,name,inactive,has_picture FROM public.technicians ORDER BY name COLLATE "C",id`)
}

func directory(ctx context.Context, db *pgxpool.Pool, query string) ([]DirectoryEntry, error) {
	rows, err := db.Query(ctx, query)
	if err != nil {
		return nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DirectoryEntry, error) {
		var e DirectoryEntry
		var hasPicture bool
		err := row.Scan(&e.ID, &e.Name, &e.Inactive, &hasPicture)
		e.PictureURL = pictureURL(e.ID, hasPicture)
		return e, err
	})
	return entries, recordError(err)
}

// Catalog manages the site's shared service, workshop or metric definitions.
// Use [Services], [Workshops] or [Metrics] to obtain the corresponding catalog.
type Catalog[T work.Service | work.Workshop | measurement.Metric] struct {
	path, table, alias, columns, insert, update string
	dest                                        func(*T) []any
	args                                        func(pgtype.UUID, T) []any
	prepare                                     func(*T) error
}

// Services returns the catalog of work the site tracks.
func Services() Catalog[work.Service] {
	return Catalog[work.Service]{"POST /api/v1/services", "public.services", "s", serviceColumns, serviceInsert, serviceUpdate,
		serviceDest, serviceArgs, prepareService}
}

// ServiceEntry includes the description and dashboard symbol for an
// active service. Retired services retain only their ID and name.
type ServiceEntry struct {
	ID pgtype.UUID `json:"id"`
	work.Service
	Inactive bool `json:"inactive"`
}

// ServiceDirectory lists workshop services by name and ID. Read an active
// definition with [Catalog.Get] for the version required to edit it.
func ServiceDirectory(ctx context.Context, db *pgxpool.Pool) ([]ServiceEntry, error) {
	rows, err := db.Query(ctx, "SELECT s.id,"+serviceColumns+`,s.deleted IS NOT NULL FROM public.services s ORDER BY s.name COLLATE "C",s.id`)
	if err != nil {
		return nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ServiceEntry, error) {
		var e ServiceEntry
		dest := append([]any{&e.ID}, serviceDest(&e.Service)...)
		err := row.Scan(append(dest, &e.Inactive)...)
		if e.Inactive {
			e.Service = work.Service{Name: e.Name}
		}
		return e, err
	})
	return entries, recordError(err)
}

func prepareService(v *work.Service) error {
	if err := v.Validate(); err != nil {
		return err
	}
	if v.IndicatorPNG != nil {
		mask, err := site.PrepareIndicator(*v.IndicatorPNG)
		if err != nil {
			return err
		}
		v.IndicatorPNG = &mask
	}
	return checkReplacementSize(v, MaxRecordBytes, "service is too large to edit")
}

// Workshops returns the catalog of external providers.
func Workshops() Catalog[work.Workshop] {
	return Catalog[work.Workshop]{"POST /api/v1/workshops", "public.workshops", "w", workshopColumns, workshopInsert, workshopUpdate,
		workshopDest, workshopArgs, func(v *work.Workshop) error { return validateName(v.Name) }}
}

func validateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return validation.Error("supply a nonblank name")
	}
	return nil
}

// Metrics returns the catalog of quantities and conditions a site records.
// A metric's result kind is fixed when created.
func Metrics() Catalog[measurement.Metric] {
	return Catalog[measurement.Metric]{"POST /api/v1/metrics", "public.metrics", "k", metricColumns, metricInsert, metricUpdate,
		metricDest, metricArgs, func(v *measurement.Metric) error { return v.Validate() }}
}

// MetricEntry includes the result kind needed for entry and the label for older readings.
type MetricEntry struct {
	ID pgtype.UUID `json:"id"`
	measurement.Metric
	Inactive bool `json:"inactive"`
}

// MetricDirectory lists full definitions by name and ID, including retired metrics.
func MetricDirectory(ctx context.Context, db *pgxpool.Pool) ([]MetricEntry, error) {
	rows, err := db.Query(ctx, "SELECT k.id,"+metricColumns+`,k.deleted IS NOT NULL FROM public.metrics k ORDER BY k.name COLLATE "C",k.id`)
	if err != nil {
		return nil, recordError(err)
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (MetricEntry, error) {
		var e MetricEntry
		dest := append([]any{&e.ID}, metricDest(&e.Metric)...)
		err := row.Scan(append(dest, &e.Inactive)...)
		return e, err
	})
	return entries, recordError(err)
}

// List returns the directory including retired names, ordered by name and ID.
func (c Catalog[T]) List(ctx context.Context, db *pgxpool.Pool) ([]DirectoryEntry, error) {
	return directory(ctx, db, "SELECT id,name,deleted IS NOT NULL,false AS has_picture FROM "+c.table+` ORDER BY name COLLATE "C",id`)
}

// Create adds a named definition. A retry with the same actor, key and
// input returns the original ID even if the definition has since retired.
func (c Catalog[T]) Create(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, v T) (pgtype.UUID, error) {
	input := v
	if err := c.prepare(&v); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, c.path, input, func(tx pgx.Tx, id pgtype.UUID) error {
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

// Replace updates a definition at the version from [Catalog.Get].
// All uses continue to refer to this ID.
func (c Catalog[T]) Replace(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, v T) error {
	if err := c.prepare(&v); err != nil {
		return err
	}
	return database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		_, current, err := c.read(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if current != version {
			return ErrStaleRecord
		}
		tag, err := tx.Exec(ctx, c.update, c.args(id, v)...)
		if err != nil {
			return recordError(err)
		}
		// Only the metric update has a fixed field in its predicate.
		if tag.RowsAffected() == 0 {
			return validation.Error("use a new metric to change result_kind")
		}
		return nil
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
	return requireLink(tx.QueryRow(ctx, "SELECT 1 FROM public.workshops WHERE id=$1 AND deleted IS NULL FOR SHARE", next),
		"workshop_id must identify an active workshop")
}
