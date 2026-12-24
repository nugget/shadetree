package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/media"
	"github.com/nugget/shadetree/internal/validation"
)

func TestOriginals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, key, other pgtype.UUID
	err := db.QueryRow(ctx, `INSERT INTO users(username) VALUES ('operator')
		RETURNING id,uuidv7(),uuidv7()`).Scan(&actor, &key, &other)
	if err != nil {
		t.Fatal(err)
	}
	const metadata = `{"content_type":"application/octet-stream","original_filename":"example.bin","source":"logger","source_reference":"test-1"}`
	u := decode[media.Upload](t, metadata)
	u.Content = []byte{0, 1, 0xff, '\n', 0}
	id, err := CreateMedia(ctx, db, actor, key, u)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := CreateMedia(ctx, db, actor, key, u); err != nil || retry != id {
		t.Fatalf("retry failed to return original ID: %v", err)
	}
	changed := u
	changed.Content = []byte{0, 2, 0xff, '\n', 0}
	if _, err := CreateMedia(ctx, db, actor, key, changed); err == nil {
		t.Fatal("accepted different bytes under the same key")
	}
	independent := media.Upload{Content: u.Content, Metadata: media.Metadata{ContentType: u.ContentType}}
	if _, err := CreateMedia(ctx, db, actor, key, independent); err == nil {
		t.Fatal("accepted different provenance under the same key")
	}
	second, err := CreateMedia(ctx, db, actor, other, independent)
	if err != nil || second == id {
		t.Fatalf("independent upload lost its identity: %v", err)
	}

	for _, tt := range []struct {
		id       pgtype.UUID
		metadata string
	}{
		{id, metadata},
		{second, `{"content_type":"application/octet-stream"}`},
	} {
		var got media.Upload
		var creator pgtype.UUID
		var digest []byte
		var size int32
		err := db.QueryRow(ctx, `SELECT content_type,original_filename,source,source_reference,added_by,sha256,byte_size
			FROM media WHERE id=$1 AND deleted IS NULL`, tt.id).Scan(&got.ContentType, &got.OriginalFilename,
			&got.Source, &got.SourceReference, &creator, &digest, &size)
		if err != nil {
			t.Fatal(err)
		}
		if encode(t, got) != tt.metadata {
			t.Fatal("unexpected metadata")
		}
		want := sha256.Sum256(u.Content)
		if creator != actor || !bytes.Equal(digest, want[:]) || int(size) != len(u.Content) {
			t.Fatal("wrong attribution, digest or byte size")
		}
		err = db.QueryRow(ctx, "SELECT content FROM media WHERE id=$1 AND deleted IS NULL", tt.id).Scan(&got.Content)
		if err != nil || !bytes.Equal(got.Content, u.Content) {
			t.Fatalf("original did not survive round trip: %v", err)
		}
	}
}

// Exercise the entire prototype schema, including targets outside the history API.
func attach(ctx context.Context, db *pgxpool.Pool, actor, key pgtype.UUID, a media.Attachment) (pgtype.UUID, error) {
	if err := a.Validate(); err != nil {
		return pgtype.UUID{}, err
	}
	return database.CreateRecord(ctx, db, actor, key, "POST /api/v1/media-attachments", a, func(tx pgx.Tx, id pgtype.UUID) error {
		_, err := tx.Exec(ctx, `INSERT INTO media_attachments
			(id,media_id,vehicle_id,fuel_fill_id,odometer_reading_id,work_record_id,squawk_id,tire_id,
			 tire_mounting_id,registration_id,service_schedule_id,measurement_id,event_id,expense_id,
			 service_guide_id,logbook_entry_id,measurement_set_id,caption)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
			id, a.MediaID, a.VehicleID, a.FuelFillID, a.OdometerReadingID, a.WorkRecordID, a.SquawkID,
			a.TireID, a.TireMountingID, a.RegistrationID, a.ServiceScheduleID, a.MeasurementID, a.EventID,
			a.ExpenseID, a.ServiceGuideID, a.LogbookEntryID, a.MeasurementSetID, a.Caption)
		if err != nil {
			return fmt.Errorf("attach original: %w", err)
		}
		return nil
	})
}

func TestAttachmentTargets(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	var actor, original, key pgtype.UUID
	err := db.QueryRow(t.Context(), `WITH tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id)
		INSERT INTO media(content_type,content) VALUES ('text/plain','synthetic')
		RETURNING (SELECT id FROM tech),id,uuidv7()`).Scan(&actor, &original, &key)
	if err != nil {
		t.Fatal(err)
	}

	// A missing target identifies the exact foreign key reached by each JSON
	// field. Each failed insert must also release the same retry key.
	for _, name := range []string{
		"vehicle_id", "fuel_fill_id", "odometer_reading_id", "work_record_id", "squawk_id",
		"tire_id", "tire_mounting_id", "registration_id", "service_schedule_id", "measurement_id",
		"event_id", "expense_id", "service_guide_id", "logbook_entry_id", "measurement_set_id",
	} {
		t.Run(name, func(t *testing.T) {
			input := fmt.Sprintf(`{"media_id":"%s","%s":"00000000-0000-0000-0000-000000000002"}`, original.String(), name)
			a := decode[media.Attachment](t, input)
			if encode(t, a) != input {
				t.Fatal("unexpected attachment")
			}
			_, err := attach(t.Context(), db, actor, key, a)
			var pe *pgconn.PgError
			if !errors.As(err, &pe) || pe.ConstraintName != "media_attachments_"+name+"_fkey" {
				t.Fatalf("expected rejection by the target foreign key: %v", err)
			}
		})
	}
}

func checkLink(t *testing.T, db *pgxpool.Pool, id, actor pgtype.UUID, want *media.Attachment) {
	t.Helper()
	var a media.Attachment
	var creator pgtype.UUID
	err := db.QueryRow(t.Context(), `SELECT a.media_id,a.vehicle_id,a.fuel_fill_id,a.odometer_reading_id,
		a.work_record_id,a.squawk_id,a.tire_id,a.tire_mounting_id,a.registration_id,a.service_schedule_id,
		a.measurement_id,a.event_id,a.expense_id,a.service_guide_id,a.logbook_entry_id,a.measurement_set_id,
		a.caption,a.added_by FROM media_attachments a JOIN media m ON m.id=a.media_id
		WHERE a.id=$1 AND a.deleted IS NULL AND m.deleted IS NULL`, id).Scan(
		&a.MediaID, &a.VehicleID, &a.FuelFillID, &a.OdometerReadingID, &a.WorkRecordID, &a.SquawkID,
		&a.TireID, &a.TireMountingID, &a.RegistrationID, &a.ServiceScheduleID, &a.MeasurementID, &a.EventID,
		&a.ExpenseID, &a.ServiceGuideID, &a.LogbookEntryID, &a.MeasurementSetID, &a.Caption, &creator)
	if want == nil && errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil || creator != actor || !reflect.DeepEqual(&a, want) {
		t.Fatalf("unexpected attachment, caption or attribution: %v", err)
	}
}

func TestSharedPhoto(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := dbtest.NewPool(t)
	var actor, job, guide, uploadKey, jobKey, guideKey, newKey pgtype.UUID
	err := db.QueryRow(ctx, `WITH
		tech AS (INSERT INTO users(username) VALUES ('technician') RETURNING id),
		car AS (INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING id),
		oil AS (INSERT INTO services(name) VALUES ('Oil change') RETURNING id),
		job AS (INSERT INTO work_records(vehicle_id,provider_kind,summary)
			SELECT id,'in_house','Test service' FROM car RETURNING id),
		guide AS (INSERT INTO service_guides(vehicle_id,service_id) SELECT car.id,oil.id FROM car,oil RETURNING id)
		SELECT tech.id,job.id,guide.id,uuidv7(),uuidv7(),uuidv7(),uuidv7() FROM tech,job,guide`).
		Scan(&actor, &job, &guide, &uploadKey, &jobKey, &guideKey, &newKey)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := CreateMedia(ctx, db, actor, uploadKey, media.Upload{Metadata: media.Metadata{ContentType: "image/jpeg"}, Content: []byte("synthetic")})
	if err != nil {
		t.Fatal(err)
	}
	visit := media.Attachment{HistoryAttachment: media.HistoryAttachment{MediaID: photo, Caption: "Before removal", WorkRecordID: &job}}
	reference := media.Attachment{HistoryAttachment: media.HistoryAttachment{MediaID: photo, Caption: "Undertray fastener locations"}, ServiceGuideID: &guide}
	jobLink, err := attach(ctx, db, actor, jobKey, visit)
	if err != nil {
		t.Fatal(err)
	}
	guideLink, err := attach(ctx, db, actor, guideKey, reference)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := attach(ctx, db, actor, guideKey, reference); err != nil || retry != guideLink {
		t.Fatalf("retry failed to return original attachment: %v", err)
	}
	checkLink(t, db, jobLink, actor, &visit)
	checkLink(t, db, guideLink, actor, &reference)

	edit := func(query string, id pgtype.UUID) {
		t.Helper()
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT set_config('shadetree.user_id',$1,true)", actor.String()); err != nil {
				return fmt.Errorf("set actor: %w", err)
			}
			tag, err := tx.Exec(ctx, query, id)
			if err != nil {
				return fmt.Errorf("edit evidence: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return pgx.ErrNoRows
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	edit("UPDATE media_attachments SET deleted=now() WHERE id=$1", guideLink)
	checkLink(t, db, guideLink, actor, nil)
	checkLink(t, db, jobLink, actor, &visit)
	replacement, err := attach(ctx, db, actor, newKey, reference)
	if err != nil || replacement == guideLink {
		t.Fatalf("expected a new link after withdrawal: %v", err)
	}
	checkLink(t, db, replacement, actor, &reference)
	edit("UPDATE media SET deleted=now() WHERE id=$1", photo)
	checkLink(t, db, jobLink, actor, nil)
	edit("UPDATE media SET deleted=NULL WHERE id=$1", photo)
	checkLink(t, db, jobLink, actor, &visit)
	checkLink(t, db, guideLink, actor, nil)
	edit("UPDATE media_attachments SET deleted=now() WHERE id=$1", replacement)
	edit("UPDATE media_attachments SET deleted=NULL WHERE id=$1", guideLink)
	checkLink(t, db, guideLink, actor, &reference)
	checkLink(t, db, jobLink, actor, &visit)
}

func TestMeasurementAttachmentWaitsForSet(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var actor, key, file, set, reading pgtype.UUID
	err := db.QueryRow(ctx, `WITH
        tech AS (INSERT INTO users(username) VALUES ('operator') RETURNING id),
        photo AS (INSERT INTO media(content_type,content) VALUES ('image/jpeg','synthetic') RETURNING id),
        car AS (INSERT INTO vehicles(display_name) VALUES ('Example') RETURNING id),
        metric AS (INSERT INTO metrics(name) VALUES ('Thickness') RETURNING id),
        panel AS (INSERT INTO measurement_sets(vehicle_id,observed_on) SELECT id,CURRENT_DATE FROM car RETURNING id),
        results AS (INSERT INTO measurements(measurement_set_id,metric_id,value,unit)
            SELECT panel.id,metric.id,n,'mm' FROM panel,metric,generate_series(1,2) n RETURNING id)
        SELECT tech.id,uuidv7(),photo.id,panel.id,results.id FROM tech,photo,panel,results LIMIT 1`).
		Scan(&actor, &key, &file, &set, &reading)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var attachErr error
	err = database.Write(ctx, db, actor, func(tx pgx.Tx) error {
		if _, _, err := observation(ctx, tx, set, true); err != nil {
			return err
		}
		wg.Go(func() {
			_, attachErr = CreateAttachment(ctx, db, actor, key, media.HistoryAttachment{MediaID: file, MeasurementID: &reading})
		})
		if err := waitForBlockedWrites(ctx, db, 1); err != nil {
			return err
		}
		// The queued attachment must leave this result unlocked and then
		// see its withdrawal after the set lock is released.
		_, err := tx.Exec(ctx, "UPDATE measurements SET deleted=now() WHERE id=$1", reading)
		return err
	})
	wg.Wait()
	if err != nil || !errors.Is(attachErr, validation.Error("measurement_id must identify an available reading")) {
		t.Fatalf("withdrawal: %v, attachment: %v", err, attachErr)
	}
}
