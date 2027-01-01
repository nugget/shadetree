package measurement_test

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/measurement"
	"github.com/nugget/shadetree/internal/store"
)

func sampleID(t *testing.T, n int) pgtype.UUID {
	t.Helper()
	var v pgtype.UUID
	if err := v.Scan(fmt.Sprintf("00000000-0000-0000-0000-%012d", n)); err != nil {
		t.Fatal(err)
	}
	return v
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	dec := json.NewDecoder(bytes.NewBufferString(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

//go:embed testdata/seed.sql
var seed string

//go:embed testdata/evidence.sql
var evidence string

func TestDEFResult(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, kind, input string
		valid             bool
	}{
		{"zero distance", "numeric", `{"def_report":"empty","value":0.0000,"unit":"mi"}`, true},
		{"kilometres", "numeric", `{"def_report":"restriction","value":10.2510,"unit":"km"}`, true},
		{"zero percent", "numeric", `{"def_report":"level","value":0,"unit":"%"}`, true},
		{"full", "numeric", `{"def_report":"level","value":100.00,"unit":"%"}`, true},
		{"unspecified", "boolean", `{"def_report":"warning","boolean_value":true}`, true},
		{"refill", "boolean", `{"def_report":"refill","boolean_value":true}`, true},
		{"clear", "boolean", `{"def_report":"cleared","boolean_value":true}`, true},
		{"negative level", "numeric", `{"def_report":"level","value":-1,"unit":"%"}`, false},
		{"over full", "numeric", `{"def_report":"level","value":100.0001,"unit":"%"}`, false},
		{"too precise", "numeric", `{"def_report":"level","value":0.00001,"unit":"%"}`, false},
		{"no level", "boolean", `{"def_report":"level","boolean_value":true}`, false},
		{"no distance", "boolean", `{"def_report":"empty","boolean_value":true}`, false},
		{"percentage range", "numeric", `{"def_report":"empty","value":40,"unit":"%"}`, false},
		{"qualifier", "numeric", `{"def_report":"empty","value":40,"unit":"mi","qualifier":"<"}`, false},
		{"trace", "numeric", `{"def_report":"restriction","qualifier":"TR","unit":"km"}`, false},
		{"oversized", "numeric", `{"def_report":"restriction","value":10000000000,"unit":"km"}`, false},
		{"negative", "numeric", `{"def_report":"empty","value":-1,"unit":"mi"}`, false},
		{"unconfirmed", "boolean", `{"def_report":"cleared","boolean_value":false}`, false},
		{"corner", "boolean", `{"def_report":"warning","boolean_value":true,"position":"left_front"}`, false},
		{"unknown", "boolean", `{"def_report":"test","boolean_value":true}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := decode[measurement.Result](t, tt.input)
			if err := result.ValidateResult(tt.kind); (err == nil) != tt.valid {
				t.Fatalf("want valid=%t, got %v", tt.valid, err)
			}
		})
	}
}

func TestObservation(t *testing.T) {
	ctx := t.Context()
	conn := dbtest.NewPool(t)
	if _, err := conn.Exec(ctx, seed); err != nil {
		t.Fatal(err)
	}
	actor := sampleID(t, 1)
	base := decode[measurement.Set](t, `{"vehicle_id":"00000000-0000-0000-0000-000000000002","observed_on":"2026-05-06"}`)
	event := sampleID(t, 4)
	count := func(t *testing.T) [3]int {
		t.Helper()
		var c [3]int
		if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM measurement_sets),(SELECT count(*) FROM measurements),(SELECT count(*) FROM api_writes)`).Scan(&c[0], &c[1], &c[2]); err != nil {
			t.Fatal(err)
		}
		return c
	}
	roundTrip := func(t *testing.T, input measurement.Set, n int) pgtype.UUID {
		t.Helper()
		encoded := encode(t, input)
		create := decode[measurement.NewSet](t, encoded)
		if encode(t, create) != encoded {
			t.Fatal("new input fields changed earlier v1 receipt bytes")
		}
		id, err := store.CreateMeasurementSet(ctx, conn, actor, sampleID(t, n), create)
		if err != nil {
			t.Fatal(err)
		}
		output, _, err := store.MeasurementSet(ctx, conn, id)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range output.Readings {
			if r.ID == nil || !r.ID.Valid {
				t.Fatal("missing reading identity")
			}
			output.Readings[i].ID = nil
		}
		if got := encode(t, output); got != encoded {
			t.Fatalf("changed on round trip:\n%s\n%s", encoded, got)
		}
		return id
	}
	t.Run("post-event pads, repeat inspection and idempotency", func(t *testing.T) {
		s := base
		s.EventID = &event
		p := decode[measurement.Pads](t, `{"rr":6.30,"rf":8.4,"lr":6.1,"lf":8.2}`)
		rs, err := p.Readings(sampleID(t, 10), "mm")
		if err != nil {
			t.Fatal(err)
		}
		s.Readings = rs
		if *rs[0].Position != "left_front" || *rs[3].Position != "right_rear" || encode(t, rs[3].Value) != "6.30" {
			t.Fatal("pad positions or scale changed")
		}
		id := roundTrip(t, s, 100)
		if again := roundTrip(t, s, 100); again != id {
			t.Fatal("retry duplicated check")
		}
		s.Readings[0].Notes = "Corrected at source"
		if _, err := store.CreateMeasurementSet(ctx, conn, actor, sampleID(t, 100), measurement.NewSet{Set: s}); err == nil {
			t.Fatal("conflicting retry accepted")
		}
		s.Readings[0].Notes = ""
		if later := roundTrip(t, s, 101); later == id {
			t.Fatal("merged checks on same day")
		}
		if c := count(t); c != [3]int{2, 8, 2} {
			t.Fatal(c)
		}
		var n int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM measurements m JOIN measurement_sets s ON s.id=m.measurement_set_id
   JOIN events e ON e.id=s.event_id WHERE s.observed_on=e.finished_on+3 AND m.position='left_front' AND s.added_by=$1 AND m.added_by=$1`, actor).Scan(&n); err != nil || n != 2 {
			t.Fatalf("history %v %d", err, n)
		}
		p.RR = nil
		if _, err := p.Readings(sampleID(t, 10), "mm"); err == nil {
			t.Fatal("incomplete corner check accepted")
		}
	})
	t.Run("rotor findings, true and false, two positions uninspected", func(t *testing.T) {
		s := base
		s.Readings = decode[[]measurement.Reading](t, `[{"metric_id":"00000000-0000-0000-0000-000000000011","position":"left_front","boolean_value":false},{"metric_id":"00000000-0000-0000-0000-000000000011","position":"right_front","boolean_value":true}]`)
		id := roundTrip(t, s, 102)
		var n, neg int
		err := conn.QueryRow(ctx, "SELECT count(*),count(*) FILTER (WHERE boolean_value IS FALSE AND value IS NULL AND unit IS NULL) FROM measurements WHERE measurement_set_id=$1", id).Scan(&n, &neg)
		if err != nil || n != 2 || neg != 1 {
			t.Fatalf("missing or false: %v %d %d", err, n, neg)
		}
	})
	t.Run("single independent fluid sample with measured zero", func(t *testing.T) {
		s := base
		s.Readings = decode[[]measurement.Reading](t, `[{"metric_id":"00000000-0000-0000-0000-000000000014","value":0.00,"unit":"%"}]`)
		roundTrip(t, s, 103)
	})
	t.Run("known midnight and source zone", func(t *testing.T) {
		s := decode[measurement.Set](t, `{
			"vehicle_id":"00000000-0000-0000-0000-000000000002",
			"observed_on":"2026-05-06","observed_at":"2026-05-06T00:00:00Z","time_zone":"UTC",
			"readings":[{"metric_id":"00000000-0000-0000-0000-000000000010",
				"position":"left_front","point":"inner","value":6.25,"unit":"mm"}]
		}`)
		roundTrip(t, s, 106)
	})
	t.Run("oil panel with exact bounds and a single report", func(t *testing.T) {
		s := base
		s.Readings = decode[[]measurement.Reading](t, `[{"metric_id":"00000000-0000-0000-0000-000000000012","value":16.00,"unit":"ppm"},{"metric_id":"00000000-0000-0000-0000-000000000013","value":0.0100,"unit":"ppm","qualifier":"<"}]`)
		id := roundTrip(t, s, 104)
		err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT set_config('shadetree.user_id',$1,true)", actor.String()); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `WITH doc AS (INSERT INTO media(content_type,content) VALUES('text/plain','synthetic panel') RETURNING id)
     INSERT INTO media_attachments(measurement_set_id,media_id) SELECT $1,id FROM doc`, id)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		var n, unique int
		err = conn.QueryRow(ctx, `SELECT count(*),count(DISTINCT a.media_id) FROM measurements m JOIN media_attachments a
     ON m.measurement_set_id=a.measurement_set_id WHERE m.measurement_set_id=$1`, id).Scan(&n, &unique)
		if err != nil || n != 2 || unique != 1 {
			t.Fatal(err, n, unique)
		}
		if _, err := conn.Exec(ctx, evidence); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("rollback on invalid final result and cross-vehicle link", func(t *testing.T) {
		before := count(t)
		s := base
		if _, err := store.CreateMeasurementSet(ctx, conn, actor, sampleID(t, 105), measurement.NewSet{Set: s}); err == nil || count(t) != before {
			t.Fatal("accepted empty observation")
		}
		p := decode[measurement.Pads](t, `{"lf":8,"rf":8,"lr":7,"rr":7}`)
		var err error
		s.Readings, err = p.Readings(sampleID(t, 10), "mm")
		if err != nil {
			t.Fatal(err)
		}
		original := s.Readings[3]
		for _, bad := range []string{
			`{"metric_id":"00000000-0000-0000-0000-000000000011","value":1,"unit":"mm"}`,
			`{"metric_id":"00000000-0000-0000-0000-000000000011","boolean_value":false,"unit":"mm"}`,
			`{"metric_id":"00000000-0000-0000-0000-000000000011"}`,
			`{"metric_id":"00000000-0000-0000-0000-000000000010","value":0,"unit":"mm","boolean_value":false}`,
			`{"metric_id":"00000000-0000-0000-0000-000000000010","value":0}`,
		} {
			s.Readings[3] = decode[measurement.Reading](t, bad)
			if _, err := store.CreateMeasurementSet(ctx, conn, actor, sampleID(t, 105), measurement.NewSet{Set: s}); err == nil || count(t) != before {
				t.Fatal("partial check or receipt persisted")
			}
		}
		s.Readings[3] = original
		s.VehicleID = sampleID(t, 3)
		s.EventID = &event
		if _, err := store.CreateMeasurementSet(ctx, conn, actor, sampleID(t, 105), measurement.NewSet{Set: s}); err == nil || count(t) != before {
			t.Fatal("cross-vehicle check persisted")
		}
		s.VehicleID = base.VehicleID
		roundTrip(t, s, 105)
	})
}
