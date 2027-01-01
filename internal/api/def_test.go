package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/store"
)

const defList = fleetPath + "/" + carID + "/def-reports"

func defOverview(t *testing.T, h http.Handler, token string) store.Overview {
	t.Helper()
	var view store.Overview
	if err := json.Unmarshal(request(t, h, 200, "GET", overviewPath, token, "", "").Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestDEFReportHistory(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	request(t, h, 401, "GET", defList, "", "", "")
	request(t, h, 404, "GET", strings.Replace(defList, carID, testKey, 1), member, "", "")
	request(t, h, 400, "GET", defList+"?offset=-1", member, "", "")
	add := func(i int, path, body string) string {
		t.Helper()
		return createdID(t, h, path, member, workKey(i), body)
	}
	page := func(query string) []store.DEFReport {
		t.Helper()
		var response defResponse
		result := request(t, h, 200, "GET", defList+query, member, "", "")
		if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil || response.Reports == nil {
			t.Fatal("invalid DEF history", err)
		}
		return response.Reports
	}
	metric := add(1, metricsPath, `{"name":"DEF range to empty","result_kind":"numeric"}`)
	fact := add(2, metricsPath, finding)
	add(3, setsPath, sampleDay+`"readings":[{"metric_id":"`+metric+`","value":500,"unit":"mi"}]}`)
	if defOverview(t, h, member).DEFReport != nil || len(page("")) != 0 {
		t.Fatal("metric name alone created a warning")
	}
	alert := sampleDay + `"observed_at":"2026-02-03T14:00:00-06:00","odometer":{"reading":12000,"unit":"mi"},
		"readings":[{"metric_id":"` + metric + `","def_report":"empty","value":500.00,"unit":"km"}]}`
	first := add(4, setsPath, alert)
	data, _ := readSet(t, h, setsPath+"/"+first, member)
	photo := sendFile(t, h, 201, member, workKey(5), "file", thumbnailPNG(t))
	link := add(6, attachmentPath, `{"media_id":"`+photo+`","measurement_id":"`+data.Readings[0].ID.String()+`"}`)
	// A late filing for an earlier instant must not resolve the warning.
	resolution := `"readings":[{"metric_id":"` + fact + `","def_report":"cleared","boolean_value":true}]}`
	add(7, setsPath, sampleDay+`"observed_at":"2026-02-03T19:00:00Z",`+resolution)
	add(8, setsPath, strings.Replace(alert, carID, otherID, 1))
	add(9, readingPath, workVehicle+`"observed_on":"2026-02-04","reading":12120,"unit":"mi"}`)
	view := defOverview(t, h, member)
	report := view.DEFReport
	if report == nil || report.MeasurementSetID.String() != first || report.Kind != "empty" ||
		report.Reading == nil || view.Reading == nil || report.Reading.Int.Cmp(view.Reading.Int) >= 0 ||
		report.ReportedUnit == nil || *report.ReportedUnit != "km" || report.Unit == nil || *report.Unit != "mi" ||
		report.ObservedAt == nil || report.ObservedAt.Hour() != 20 || report.ObservedAt.Location() != time.UTC ||
		report.TimeZone == nil || *report.TimeZone != "-06:00" || len(report.MediaIDs) != 1 || report.MediaIDs[0].String() != photo {
		t.Fatal("lost the latest dashboard observation, its original mileage, source time or evidence")
	}
	if rows := page(""); len(rows) != 2 || rows[0].MeasurementSetID != report.MeasurementSetID || rows[1].Kind != "cleared" {
		t.Fatal("report history and overview disagree")
	}
	target := attachmentPath + "/" + link
	request(t, h, 204, "DELETE", target, admin, workTag(t, h, target, admin), "")
	if len(page("")[0].MediaIDs) != 0 {
		t.Fatal("withdrawn evidence still visible")
	}
	last := add(10, setsPath, sampleDay+resolution)
	if latest := defOverview(t, h, member).DEFReport; latest == nil || latest.Kind != "cleared" || latest.Reading != nil {
		t.Fatal("date-only clearance lost or inherited an odometer")
	}
	if rows := page("?offset=1"); len(rows) != 2 {
		t.Fatal("clearance lost earlier reports")
	}
	path := setsPath + "/" + last
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
	if latest := defOverview(t, h, member).DEFReport; latest == nil || latest.MeasurementSetID.String() != first {
		t.Fatal("withdrawn clearance still applies")
	}
}

func TestDEFReportNeedsContemporaneousMileage(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	metric := createdID(t, h, metricsPath, member, workKey(1), quantity)
	for i, body := range []string{
		standalone,
		sampleDay + `"origin":"synthetic","reading":100,"unit":"mi"}`,
		sampleDay + `"observed_at":"2026-02-03T08:00:00Z","reading":110,"unit":"mi"}`,
	} {
		reading := createdID(t, h, readingPath, member, workKey(10+i), body)
		set := sampleDay + `"observed_at":"2026-02-03T09:00:00Z","odometer_reading_id":"` + reading + `",
			"readings":[{"metric_id":"` + metric + `","def_report":"restriction","value":0,"unit":"mi"}]}`
		id := createdID(t, h, setsPath, member, workKey(20+i), set)
		report := defOverview(t, h, member).DEFReport
		if report == nil || report.MeasurementSetID.String() != id || report.Value == nil || report.Value.Int.Sign() != 0 ||
			report.Reading != nil || report.Unit != nil {
			t.Fatal("invalid anchor changed the reported zero or established an estimate")
		}
	}
}
