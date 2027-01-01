package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/store"
)

type historySource struct {
	table, attachment string
	vehicle           bool
}

// Include both direct vehicle records and indirect evidence such as a
// measurement within a set or a tire that has been installed on the car.
func historySources(t *testing.T, db *pgxpool.Pool) []historySource {
	t.Helper()
	rows, err := db.Query(t.Context(), `WITH records AS (
		SELECT DISTINCT conrelid AS id FROM pg_catalog.pg_constraint
		WHERE contype='f' AND confrelid='public.vehicles'::regclass
	), targets AS (
		SELECT fk.confrelid AS id, col.attname
		FROM pg_catalog.pg_constraint fk
		JOIN pg_catalog.pg_attribute col ON col.attrelid=fk.conrelid AND col.attnum=fk.conkey[1]
		WHERE fk.contype='f' AND fk.conrelid='public.media_attachments'::regclass
		-- The original and the two attribution fields are not destinations.
		AND col.attname NOT IN ('media_id','added_by','changed_by')
	)
	SELECT c.relname, coalesce(t.attname,''), r.id IS NOT NULL
	FROM records r FULL JOIN targets t USING (id)
	JOIN pg_catalog.pg_class c ON c.oid=coalesce(r.id,t.id)
	ORDER BY c.relname,t.attname`)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (historySource, error) {
		var s historySource
		err := row.Scan(&s.table, &s.attachment, &s.vehicle)
		return s, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

type historyRecord struct {
	id, kind string
}

func historyRecords(t *testing.T, h http.Handler, member string) map[string]historyRecord {
	t.Helper()
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	a := makeAssembly(t, h, member, 1, "Street", "")
	metric := add(4, metricsPath, quantity)
	set := add(5, setsPath, sampleDay+`"readings":[{"metric_id":"`+metric+`","value":0,"unit":"ppm"}]}`)
	data, _ := readSet(t, h, setsPath+"/"+set, member)
	service := add(6, servicesPath, `{"name":"Inspection"}`)
	schedule := add(7, schedulesPath, workVehicle+`"service_id":"`+service+`","source":"owner","schedule_kind":"rolling","interval_months":12}`)
	report := add(12, squawkPath, simpleReport+"}")
	return map[string]historyRecord{
		"fuel_fills":        {add(8, fillPath, minimalFill+"}"), "fuel"},
		"work_records":      {add(9, workPath, simpleVisit+`,"squawks":[{"squawk_id":"`+report+`"}]}`), "work"},
		"events":            {add(10, eventsPath, trackPlan), "event"},
		"logbook_entries":   {add(11, logbookPath, dayNote+`,"body":"Test drive"}`), "logbook"},
		"measurement_sets":  {set, "measurement"},
		"squawks":           {report, "squawk"},
		"expenses":          {add(13, expensePath, workVehicle+`"incurred_on":"2026-01-02","description":"Entry fee","cost":0}`), "expense"},
		"registrations":     {add(14, registrationPath, workVehicle+`"expires_on":"2026-01-03"}`), "registration"},
		"wheel_changes":     {add(15, changesPath, wheelSwap(4, "", a.fitted("left_front"))), "wheels"},
		"odometer_readings": {add(16, readingPath, standalone), "odometer"},
		// These targets have evidence but no timeline row of their own.
		"vehicles":          {id: carID},
		"service_schedules": {id: schedule},
		"tires":             {id: a.tire},
		"tire_mountings":    {id: a.mount},
		"measurements":      {id: data.Readings[0].ID.String()},
	}
}

// Verify actual results through the restricted login. Each file is distinct
// so evidence on another record cannot mask a missing join.
func TestVehicleRecordCoverage(t *testing.T) {
	t.Parallel()
	h, db, reader, member := historyFixture(t)
	records := historyRecords(t, h, member)
	links := make(map[string]string)
	files := make(map[string]string)
	for i, source := range historySources(t, db) {
		table := source.table
		switch table {
		case "service_guides": // Reserved for future use and unavailable to the application.
			continue
		case "media_attachments": // Links supply evidence to their targets.
			continue
		case "event_vehicles", "event_odometer_readings": // The event row represents its participants and links.
			continue
		case "wheel_installations": // The wheel change represents all its installation periods.
			continue
		case "work_updates": // Posts group work attachments. TestWorkJournal checks the single job row.
			continue
		case "work_record_squawks": // Each outcome belongs to the visit that recorded it.
			continue
		case "wheel_sets": // Ownership dates describe inventory. Vehicle use appears through wheel changes.
			continue
		}
		record, ok := records[table]
		if !ok {
			t.Errorf("missing history fixture for %s", table)
			continue
		}
		// A schedule is a rule. Its completed work appears on the timeline.
		if source.vehicle && record.kind == "" && table != "service_schedules" {
			t.Errorf("missing activity kind for %s", table)
		}
		if source.attachment == "" {
			continue
		}
		file := sendFile(t, h, 201, member, workKey(100+2*i), "file", "evidence for "+table)
		body := fmt.Sprintf(`{"media_id":%q,%q:%q}`, file, source.attachment, record.id)
		link := createdID(t, h, attachmentPath, member, workKey(101+2*i), body)
		links[link] = table
		files[table] = file
	}
	checkVehicleLinks(t, h, reader, links)
	checkTimelineRecords(t, activityPage(t, h, reader, "").Activity, records, files)
}

func checkVehicleLinks(t *testing.T, h http.Handler, reader string, links map[string]string) {
	t.Helper()
	var page attachmentsResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", attachmentList, reader, "", "").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, a := range page.Attachments {
		delete(links, a.ID.String())
	}
	for _, table := range links {
		t.Errorf("vehicle attachment history omits %s", table)
	}
}

func checkTimelineRecords(t *testing.T, rows []store.ActivityEntry, records map[string]historyRecord, files map[string]string) {
	t.Helper()
	byID := make(map[string]store.ActivityEntry)
	for _, row := range rows {
		byID[row.ID.String()] = row
	}
	for table, record := range records {
		if files[table] == "" && table != "wheel_changes" { // Evidence belongs to tires and mountings.
			t.Errorf("missing attachment target for %s", table)
		}
		if record.kind == "" {
			continue
		}
		row, ok := byID[record.id]
		if !ok || row.Kind != record.kind {
			t.Errorf("timeline omits %s as %s", table, record.kind)
			continue
		}
		checkEvidence := func(source string) {
			for _, id := range row.MediaIDs {
				if id.String() == files[source] {
					return
				}
			}
			t.Errorf("timeline evidence omits %s", source)
		}
		if files[table] != "" {
			checkEvidence(table)
		}
		if table == "measurement_sets" {
			checkEvidence("measurements")
		}
	}
}
