package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/vehicle"
)

func TestMeasurementWithOdometerAndOriginal(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	metric := createdID(t, h, metricsPath, member, workKey(1), `{"name":"DEF range","result_kind":"numeric"}`)
	photo := sendFile(t, h, 201, member, workKey(2), "file", "synthetic display")
	body := sampleDay + `"observed_at":"2026-02-03T23:30:00-06:00","media_id":"` + photo + `",
		"odometer":{"reading":12000.25,"unit":"km"},
		"readings":[{"metric_id":"` + metric + `","def_report":"restriction","value":0.0000,"unit":"mi"}]}`
	count := func(want int) {
		t.Helper()
		var meter, sets, results, links int
		err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM odometer_readings),
			(SELECT count(*) FROM measurement_sets), (SELECT count(*) FROM measurements),
			(SELECT count(*) FROM media_attachments)`).Scan(&meter, &sets, &results, &links)
		if err != nil || meter != want || sets != want || results != want || links != want {
			t.Fatalf("expected %d of each, got %d meters, %d sets, %d results, %d links: %v", want, meter, sets, results, links, err)
		}
	}
	key := workKey(3)
	// A missing original is discovered after the new readings have been
	// inserted. Roll them back and keep the same request key available.
	for _, bad := range []string{
		strings.Replace(body, photo, carID, 1),
		strings.Replace(body, "12000.25", "-1", 1),
		strings.Replace(body, "12000.25", "12.00001", 1),
		strings.Replace(body, "km", "ft", 1),
		strings.Replace(body, `"odometer":`, `"odometer_reading_id":"`+otherID+`","odometer":`, 1),
		strings.Replace(body, "0.0000", "-0.0001", 1),
	} {
		request(t, h, 422, "POST", setsPath, member, key, bad)
		count(0)
	}
	id := createdID(t, h, setsPath, member, key, body)
	if createdID(t, h, setsPath, member, key, body) != id {
		t.Fatal("replay changed measurement ID")
	}
	request(t, h, 409, "POST", setsPath, member, key, strings.Replace(body, "12000.25", "12001", 1))
	request(t, h, 409, "POST", setsPath, member, key, strings.Replace(body, photo, carID, 1))
	count(1)
	path := setsPath + "/" + id
	s, tag := readSet(t, h, path, member)
	if s.OdometerReadingID == nil || s.TimeZone == nil || *s.TimeZone != "-06:00" ||
		s.Readings[0].DEFReport == nil || *s.Readings[0].DEFReport != "restriction" || !strings.Contains(setJSON(t, s), `"value":0.0000`) {
		t.Fatal("lost odometer link, source offset, restriction or reported zero")
	}
	request(t, h, 400, "PUT", path, member, tag, body)
	meterPath := readingPath + "/" + s.OdometerReadingID.String()
	response := request(t, h, 200, "GET", meterPath, member, "", "")
	var meter vehicle.OdometerReading
	if err := json.Unmarshal(response.Body.Bytes(), &meter); err != nil {
		t.Fatal(err)
	}
	if meter.ObservedAt == nil || s.ObservedAt == nil || !meter.ObservedAt.Equal(*s.ObservedAt) || meter.ObservedOn != s.ObservedOn ||
		meter.TimeZone == nil || *meter.TimeZone != *s.TimeZone || meter.Origin == nil || *meter.Origin != "observed" ||
		meter.Unit != "km" || !strings.Contains(response.Body.String(), `"reading":12000.2500`) {
		t.Fatal("paired odometer lost its value, observation time or origin")
	}
	request(t, h, 422, "DELETE", meterPath, admin, response.Header().Get("ETag"), "")
	links := request(t, h, 200, "GET", attachmentList, member, "", "").Body.String()
	if !strings.Contains(links, `"media_id":"`+photo+`"`) || !strings.Contains(links, `"measurement_set_id":"`+id+`"`) {
		t.Fatal("original was not attached to the set")
	}
}

func TestDEFReportCorrection(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	metric := createdID(t, h, metricsPath, member, workKey(1), quantity)
	body := sampleDay + `"readings":[{"metric_id":"` + metric + `","value":500,"unit":"mi"},
		{"metric_id":"` + metric + `","value":450,"unit":"mi","def_report":"empty"}]}`
	path := setsPath + "/" + createdID(t, h, setsPath, member, workKey(2), body)
	s, tag := readSet(t, h, path, member)
	if s.Readings[0].DEFReport != nil {
		s.Readings[0], s.Readings[1] = s.Readings[1], s.Readings[0]
	}
	// Apply the new designation first in the submitted order. The previous
	// designation must be removed before the new one can take its place.
	s.Readings[0].DEFReport = s.Readings[1].DEFReport
	request(t, h, 422, "PUT", path, member, tag, setJSON(t, s))
	missing := s
	missing.Readings = s.Readings[:1]
	request(t, h, 422, "PUT", path, member, tag, setJSON(t, missing))
	s.Readings[1].DEFReport = nil
	request(t, h, 204, "PUT", path, member, tag, setJSON(t, s))
	saved, current := readSet(t, h, path, member)
	if current == tag || saved.OdometerReadingID != nil {
		t.Fatal("correction did not advance the version or invented an odometer link")
	}
	for _, r := range saved.Readings {
		if (r.DEFReport != nil) != (*r.ID == *s.Readings[0].ID) {
			t.Fatal("DEF report lost its result identity")
		}
	}
}
