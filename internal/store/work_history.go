package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Check visibility in the page query too. A withdrawn visit retains its
// links, and historyPageFor only checks the parent on an empty page.
const workByID = visibleWork + " AND w.id=$1"
const workParent = "SELECT 1" + workByID
const visibleWorkID = "SELECT w.id" + workByID

// WorkMeasurements lists observations explicitly linked to the visit in
// [MeasurementHistory] order. A nil next offset ends the history.
func WorkMeasurements(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]MeasurementEntry, *int, error) {
	const query = "SELECT s.id," + setColumns + visibleSets + " AND s.work_record_id=(" + visibleWorkID + ")" + measurementOrder
	return historyPageFor(ctx, db, id, offset, query, workParent, scanMeasurement)
}

// WorkSquawks lists the visit's visible reports, newest filing first.
// The visit itself holds each outcome. A nil next offset ends the history.
func WorkSquawks(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]SquawkEntry, *int, error) {
	const query = listSquawks + ` AND EXISTS (SELECT FROM public.work_record_squawks a
        WHERE a.squawk_id=q.id AND a.deleted IS NULL AND a.work_record_id=(` + visibleWorkID + `))
        ORDER BY q.added DESC,q.id DESC LIMIT $2 OFFSET $3`
	return historyPageFor(ctx, db, id, offset, query, workParent, scanSquawk)
}

// WorkWheelChanges lists checkpoints linked to a service on the visit in
// [WheelHistory] order. A nil next offset ends the history.
func WorkWheelChanges(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]ChangeEntry, *int, error) {
	const query = changeQuery + " AND c.work_record_id=(" + visibleWorkID + ")" + changeOrder
	return historyPageFor(ctx, db, id, offset, query, workParent,
		func(row pgx.CollectableRow) (ChangeEntry, error) { return scanChange(row) })
}

// WorkMountings lists tire and wheel pairings linked through performed
// services, latest mounting day first and undated last. A nil next offset
// ends the history.
func WorkMountings(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]MountingEntry, *int, error) {
	const query = "SELECT m.id," + mountingColumns + ` FROM public.tire_mountings m
        JOIN public.work_record_services s ON s.id=m.work_record_service_id
        WHERE m.deleted IS NULL AND s.deleted IS NULL AND s.work_record_id=(` + visibleWorkID + `)
        ORDER BY m.mounted_on DESC NULLS LAST,m.id DESC LIMIT $2 OFFSET $3`
	return historyPageFor(ctx, db, id, offset, query, workParent, func(row pgx.CollectableRow) (MountingEntry, error) {
		var e MountingEntry
		err := row.Scan(append([]any{&e.ID}, mountingDest(&e.Mounting)...)...)
		return e, err
	})
}

// WorkAttachments lists each visible link to the visit, its intake or
// outgoing reading, linked reports, observations and their individual
// results, or service mountings. Captions and destinations belong to the
// link. Order and pagination match [AttachmentHistory].
func WorkAttachments(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]AttachmentEntry, *int, error) {
	const query = attachmentList + ` AND EXISTS (
        SELECT 1 FROM public.work_records job JOIN public.vehicles car ON car.id=job.vehicle_id
        WHERE job.id=$1 AND job.deleted IS NULL AND car.deleted IS NULL AND (
            w.id=job.id OR r.id IN (job.odometer_in_id,job.odometer_out_id) OR s.work_record_id=job.id
            OR EXISTS (SELECT FROM public.work_record_squawks link WHERE link.work_record_id=job.id
                AND link.squawk_id=q.id AND link.deleted IS NULL)
            OR EXISTS (SELECT FROM public.work_record_services service WHERE service.work_record_id=job.id
                AND service.id=tm.work_record_service_id AND service.deleted IS NULL)
        ))` + attachmentOrder
	return historyPageFor(ctx, db, id, offset, query, workParent, scanAttachment)
}

// OpenWork lists incomplete jobs for a vehicle, most recently filed first,
// including undated jobs. A nil next offset ends the list.
func OpenWork(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]WorkEntry, *int, error) {
	const query = "SELECT w.id," + visitColumns + visitLinks + visibleWork + ` AND w.vehicle_id=$1 AND w.completed_on IS NULL
        ORDER BY w.added DESC,w.id DESC LIMIT $2 OFFSET $3`
	return historyPage(ctx, db, id, offset, query, scanVisit)
}
