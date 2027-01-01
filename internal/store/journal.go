package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/validation"
	"github.com/nugget/shadetree/internal/work"
)

// JournalEntry identifies a post or a linked measurement set by kind and
// ID. Added is the filing time, independent of any measurement date.
// AddedBy identifies the original contributor when known. MediaIDs lists
// visible originals grouped by a post, in attachment order.
type JournalEntry struct {
	ID       pgtype.UUID   `json:"id"`
	Kind     string        `json:"kind"`
	Added    time.Time     `json:"added"`
	AddedBy  *pgtype.UUID  `json:"added_by,omitempty"`
	Notes    string        `json:"notes,omitempty"`
	MediaIDs []pgtype.UUID `json:"media_ids,omitempty"`
}

const journalFiles = `ARRAY(SELECT a.media_id FROM public.media_attachments a
    JOIN public.media m ON m.id=a.media_id
    WHERE a.work_update_id=j.id AND a.deleted IS NULL AND m.deleted IS NULL ORDER BY a.id)`

// WorkJournal lists a job's contributions in reverse filing order. A
// measurement appears only while linked, without copying its results into
// a post. A nil next offset ends the history.
func WorkJournal(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID, offset int) ([]JournalEntry, *int, error) {
	const query = `SELECT j.id,j.kind,j.added,j.added_by,j.notes,
        CASE WHEN j.kind='update' THEN ` + journalFiles + ` END FROM (
            SELECT id,'update' AS kind,added,added_by,notes,work_record_id
              FROM public.work_updates WHERE deleted IS NULL
            UNION ALL
            SELECT id,'measurement',added,added_by,notes,work_record_id
              FROM public.measurement_sets WHERE deleted IS NULL
        ) j WHERE j.work_record_id=(` + visibleWorkID + `)
        ORDER BY j.added DESC,j.id DESC,j.kind LIMIT $2 OFFSET $3`
	return historyPageFor(ctx, db, id, offset, query, workParent, func(row pgx.CollectableRow) (JournalEntry, error) {
		var e JournalEntry
		err := row.Scan(&e.ID, &e.Kind, &e.Added, &e.AddedBy, &e.Notes, &e.MediaIDs)
		return e, err
	})
}

// CreateWorkUpdate adds one independently retryable post. Original uploads
// precede the post. No partial set of links or empty post survives failure.
func CreateWorkUpdate(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, post work.Post) (pgtype.UUID, error) {
	if err := validatePost(post); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/work-updates", post, func(tx pgx.Tx, id pgtype.UUID) error {
		if err := requireLink(tx.QueryRow(ctx, workParent+" FOR SHARE", post.WorkRecordID),
			"work_record_id must identify an available job"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, journalInsert, journalArgs(id, post.Update)...); err != nil {
			return recordError(err)
		}
		if len(post.MediaIDs) == 0 {
			return nil
		}
		// A single statement locks originals against withdrawal and follows
		// the submitted order when assigning attachment IDs.
		tag, err := tx.Exec(ctx, `INSERT INTO public.media_attachments (media_id,work_record_id,work_update_id)
            SELECT m.id,$2,$3 FROM unnest($1::uuid[]) WITH ORDINALITY AS f(id,n)
            JOIN public.media m ON m.id=f.id WHERE m.deleted IS NULL ORDER BY f.n FOR SHARE OF m`,
			post.MediaIDs, post.WorkRecordID, id)
		if err != nil {
			return recordError(err)
		}
		if tag.RowsAffected() != int64(len(post.MediaIDs)) {
			return validation.Error("media_ids must identify available originals")
		}
		return nil
	})
}

func validatePost(post work.Post) error {
	if err := post.Validate(); err != nil {
		return err
	}
	return checkReplacementSize(post, MaxRecordBytes, "the complete update must fit in 64 KiB")
}

// WorkUpdate returns the editable post and its version, including visible
// file IDs. Withdrawing the job also hides its journal.
func WorkUpdate(ctx context.Context, db *pgxpool.Pool, id pgtype.UUID) (work.Post, string, error) {
	return workUpdate(ctx, db, id, false)
}

func workUpdate(ctx context.Context, db rowReader, id pgtype.UUID, lock bool) (work.Post, string, error) {
	const visible = ` FROM public.work_updates j JOIN public.work_records w ON w.id=j.work_record_id
        JOIN public.vehicles v ON v.id=w.vehicle_id
        WHERE j.id=$1 AND j.deleted IS NULL AND w.deleted IS NULL AND v.deleted IS NULL`
	query := "SELECT " + journalColumns + "," + journalFiles + visible
	if lock {
		query += " FOR NO KEY UPDATE OF j FOR SHARE OF w,v"
	}
	var post work.Post
	err := db.QueryRow(ctx, query, id).Scan(append(journalDest(&post.Update), &post.MediaIDs)...)
	if err != nil {
		return work.Post{}, "", recordError(err)
	}
	version, err := recordVersion(id, post)
	return post, version, err
}

// ReplaceWorkUpdate corrects the text at the version from [WorkUpdate].
// The original contributor, job and attachment destinations stay fixed.
func ReplaceWorkUpdate(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string, post work.Post) error {
	if err := validatePost(post); err != nil {
		return err
	}
	return editHistory(ctx, db, actor, id, version, workUpdate, func(tx pgx.Tx, old work.Post) error {
		if old.WorkRecordID != post.WorkRecordID || !slices.Equal(old.MediaIDs, post.MediaIDs) {
			return validation.Error("keep the job and files when correcting a post")
		}
		_, err := tx.Exec(ctx, journalUpdate, journalArgs(id, post.Update)...)
		return recordError(err)
	})
}

// WithdrawWorkUpdate hides the post and its job links together. The
// originals and their independent uses remain in the archive.
func WithdrawWorkUpdate(ctx context.Context, db *pgxpool.Pool, actor, id pgtype.UUID, version string) error {
	return withdraw(ctx, db, actor, id, version, workUpdate, `WITH files AS (
        UPDATE public.media_attachments SET deleted=now() WHERE work_update_id=$1 AND deleted IS NULL)
        UPDATE public.work_updates SET deleted=now() WHERE id=$1 AND deleted IS NULL`)
}
