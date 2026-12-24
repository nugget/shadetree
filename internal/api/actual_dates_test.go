package api

import (
	"strings"
	"testing"
)

func TestActualDates(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	for i, tc := range []struct{ path, field, body string }{
		{fleetPath, "acquired_on", `{"display_name":"Car","acquired_on":"0026-04-15"}`},
		{fleetPath, "first_in_service_on", `{"display_name":"Car","first_in_service_on":"9999-04-15"}`},
		{fillPath, "filled_on", strings.Replace(minimalFill, "2026", "0026", 1) + "}"},
		{readingPath, "observed_on", strings.Replace(standalone, "2026", "9999", 1)},
		{expensePath, "incurred_on", workVehicle + `"description":"Toll","incurred_on":"9999-04-15","cost":1}`},
		{registrationPath, "issued_on", workVehicle + `"issued_on":"9999-04-15"}`},
		{eventsPath, "started_on", tripPlan + `,"started_on":"0026-04-15"}`},
		{eventsPath, "finished_on", tripPlan + `,"finished_on":"9999-04-15"}`},
		{logbookPath, "occurred_on", workVehicle + `"occurred_on":"0026-04-15"}`},
		{workPath, "started_on", simpleVisit + `,"started_on":"9999-04-15"}`},
		{workPath, "completed_on", simpleVisit + `,"completed_on":"0026-04-15"}`},
		{squawkPath, "observed_on", simpleReport + `,"observed_on":"9999-04-15"}`},
		{setsPath, "observed_on", workVehicle + `"observed_on":"9999-04-15","readings":[{"metric_id":"` + testKey + `","boolean_value":false}]}`},
		{changesPath, "performed_on", workVehicle + `"performed_on":"9999-04-15","positions":[{"position":"left_front","remove":true}]}`},
		{wheelsPath, "retired_on", `{"name":"Front","retired_on":"9999-04-15"}`},
		{tiresPath, "retired_on", `{"name":"Street","retired_on":"0026-04-15"}`},
		{mountingsPath, "mounted_on", `{"wheel_id":"` + testKey + `","tire_id":"` + nextKey + `","mounted_on":"9999-04-15"}`},
		{mountingsPath, "dismounted_on", `{"wheel_id":"` + testKey + `","tire_id":"` + nextKey + `","dismounted_on":"9999-04-15"}`},
	} {
		t.Run(tc.path+"/"+tc.field, func(t *testing.T) {
			res := request(t, h, 422, "POST", tc.path, member, workKey(i+100), tc.body)
			if !strings.Contains(res.Body.String(), tc.field) {
				t.Errorf("expected error naming %s", tc.field)
			}
		})
	}

	// Planned days, effective dates and deadlines can be far ahead.
	createdID(t, h, eventsPath, member, workKey(1), strings.ReplaceAll(tripPlan, "2026", "2099")+"}")
	createdID(t, h, registrationPath, member, workKey(2), workVehicle+`"starts_on":"2099-01-01","expires_on":"2100-01-01","remind_on":"2099-12-01"}`)
	createdID(t, h, squawkPath, member, workKey(3), simpleReport+`,"scheduled_for":"2099-01-01","due_on":"2099-01-02","review_on":"2099-01-03"}`)
	createdID(t, h, fleetPath, member, workKey(4), `{"display_name":"Planned","retired_on":"2099-01-01"}`)

	// Use a different workshop day from the server's UTC date.
	if _, err := db.Exec(t.Context(), `UPDATE site_settings SET time_zone=CASE
		WHEN extract(hour FROM CURRENT_TIMESTAMP)<11 THEN 'Etc/GMT+12' ELSE 'Pacific/Kiritimati' END`); err != nil {
		t.Fatal(err)
	}
	var tomorrow, later string
	if err := db.QueryRow(t.Context(), `SELECT (evaluated_on+1)::text,(evaluated_on+2)::text FROM workshop_calendar`).Scan(&tomorrow, &later); err != nil {
		t.Fatal(err)
	}
	path := fillPath + "/" + createdID(t, h, fillPath, member, workKey(5), strings.Replace(minimalFill, "2026-01-01", tomorrow, 1)+"}")
	tag := workTag(t, h, path, member)
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(minimalFill, "2026-01-01", later, 1)+"}")
	request(t, h, 204, "PUT", path, member, tag, minimalFill+"}")
}
