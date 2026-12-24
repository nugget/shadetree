package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
)

const destination = `{"vehicle_id":"` + otherID + `"}`

func TestReassignIndependentRecords(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	for _, tc := range []struct{ collection, body, key string }{
		{readingPath, standalone, testKey},
		{fillPath, minimalFill + `,"brand":"Example","station":"North","card_present":false}`, fillKey},
	} {
		id := createdID(t, h, tc.collection, tech, tc.key, tc.body)
		path := tc.collection + "/" + id
		old := request(t, h, 200, "GET", path, editor, "", "")
		tag := old.Header().Get("ETag")
		request(t, h, 428, "PATCH", path, editor, "", destination)
		request(t, h, 400, "PATCH", path, editor, "*", destination)
		request(t, h, 412, "PATCH", path, editor, `"stale"`, destination)
		request(t, h, 400, "PATCH", path, editor, tag, tc.body)
		request(t, h, 422, "PATCH", path, editor, tag, "{}")
		request(t, h, 422, "PATCH", path, editor, tag, strings.Replace(destination, otherID, carID, 1))
		request(t, h, 422, "PATCH", path, editor, tag, strings.Replace(destination, otherID, nextKey, 1))
		request(t, h, 422, "PUT", path, editor, tag, strings.Replace(old.Body.String(), carID, otherID, 1))
		if tc.collection == fillPath {
			request(t, h, 422, "PATCH", path, editor, tag, `{"vehicle_id":"`+otherID+`","odometer_reading_etag":"unexpected"}`)
		}
		request(t, h, 204, "PATCH", path, editor, tag, destination)
		request(t, h, 412, "PATCH", path, editor, tag, destination)
		if createdID(t, h, tc.collection, tech, tc.key, tc.body) != id {
			t.Fatal("correction changed the original receipt")
		}
		after := request(t, h, 200, "GET", path, editor, "", "")
		if after.Body.String() != strings.Replace(old.Body.String(), carID, otherID, 1) || after.Header().Get("ETag") == tag {
			t.Fatal("expected only vehicle_id and the ETag to change")
		}
	}
	if _, err := db.Exec(t.Context(), "UPDATE vehicles SET deleted=now() WHERE id=$1", carID); err != nil {
		t.Fatal(err)
	}
	id := createdID(t, h, readingPath, tech, testKey, standalone)
	path := readingPath + "/" + id
	tag := request(t, h, 200, "GET", path, editor, "", "").Header().Get("ETag")
	request(t, h, 422, "PATCH", path, editor, tag, strings.Replace(destination, otherID, carID, 1))
}

func TestReassignPurchase(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	const purchase = minimalFill + `,"odometer":{"reading":123.4,"unit":"km"},"cost":42.50,"currency":"CAD"}`
	id := createdID(t, h, fillPath, tech, testKey, purchase)
	path := fillPath + "/" + id
	fill := request(t, h, 200, "GET", path, editor, "", "")
	var f fuel.Fill
	if err := json.Unmarshal(fill.Body.Bytes(), &f); err != nil || f.OdometerReadingID == nil {
		t.Fatal("missing linked reading")
	}
	meterID := f.OdometerReadingID.String()
	meter := readingPath + "/" + meterID
	tag := func(path string) string {
		return request(t, h, 200, "GET", path, editor, "", "").Header().Get("ETag")
	}
	fillTag, readingTag := fill.Header().Get("ETag"), tag(meter)
	paired := func(etag string) string {
		return fmt.Sprintf(`{"vehicle_id":"%s","odometer_reading_etag":%q}`, otherID, etag)
	}
	request(t, h, 422, "PATCH", meter, editor, readingTag, destination)
	request(t, h, 422, "PATCH", path, editor, fillTag, destination)
	request(t, h, 412, "PATCH", path, editor, readingTag, paired(readingTag))

	// Editing the reading does not change the fill's own ETag.
	request(t, h, 204, "PUT", meter, tech, readingTag, standalone)
	request(t, h, 412, "PATCH", path, editor, fillTag, paired(readingTag))
	readingTag = tag(meter)
	// A second link to the original vehicle prevents either row moving.
	profile := fleetPath + "/" + carID
	request(t, h, 204, "PUT", profile, tech, tag(profile), `{"display_name":"Car","odometer_in_id":"`+meterID+`"}`)
	r := request(t, h, 422, "PATCH", path, editor, fillTag, paired(readingTag))
	if !strings.Contains(r.Body.String(), "another record") || tag(meter) != readingTag || tag(path) != fillTag {
		t.Fatal("a blocked correction must explain the conflict and preserve both records")
	}
	request(t, h, 204, "PUT", profile, tech, tag(profile), `{"display_name":"Car"}`)

	media := sendFile(t, h, 201, tech, fillKey, "file", "private")
	link := createdID(t, h, attachmentPath, tech, nextKey, `{"media_id":"`+media+`","fuel_fill_id":"`+id+`"}`)
	request(t, h, 204, "PATCH", path, editor, fillTag, paired(readingTag))
	if tag(meter) == readingTag || tag(path) == fillTag || createdID(t, h, fillPath, tech, testKey, purchase) != id {
		t.Fatal("expected new versions and the same create receipt")
	}
	for list, record := range map[string]string{fillList: id, readingList: meterID, attachmentList: link} {
		original := request(t, h, 200, "GET", list, tech, "", "")
		moved := request(t, h, 200, "GET", strings.Replace(list, carID, otherID, 1), tech, "", "")
		if strings.Contains(original.Body.String(), record) || !strings.Contains(moved.Body.String(), record) {
			t.Errorf("history failed to follow the correction for %s", list)
		}
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT f.vehicle_id=$1 AND r.vehicle_id=$1 AND r.id=$2
		AND r.reading=0 AND r.unit='mi' AND f.cost=42.50 AND f.currency='CAD'
		AND f.added_by=tech.id AND r.added_by=tech.id AND f.changed_by=editor.id AND r.changed_by=editor.id
		FROM fuel_fills f JOIN odometer_readings r ON r.id=f.odometer_reading_id
		JOIN users tech ON tech.username='tech' JOIN users editor ON editor.username='editor'
		WHERE f.id=$3`, otherID, meterID, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("invalid purchase, assignment or attribution after correction: %v", err)
	}
}

func TestLeaveReadingOnOriginalVehicle(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	meter := createdID(t, h, readingPath, tech, testKey, standalone)
	id := createdID(t, h, fillPath, tech, fillKey, minimalFill+`,"odometer_reading_id":"`+meter+`"}`)
	path := fillPath + "/" + id
	tag := func(path string) string {
		return request(t, h, 200, "GET", path, editor, "", "").Header().Get("ETag")
	}
	fillTag := tag(path)
	paired := fmt.Sprintf(`{"vehicle_id":"%s","odometer_reading_etag":%q}`, otherID, tag(readingPath+"/"+meter))
	if _, err := db.Exec(t.Context(), "UPDATE odometer_readings SET deleted=now() WHERE id=$1", meter); err != nil {
		t.Fatal(err)
	}
	request(t, h, 404, "PATCH", path, editor, fillTag, paired)
	request(t, h, 204, "PUT", path, editor, fillTag, minimalFill+"}")
	request(t, h, 204, "PATCH", path, editor, tag(path), destination)
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT f.vehicle_id=$1 AND f.odometer_reading_id IS NULL AND r.vehicle_id=$2 AND r.deleted IS NOT NULL
		FROM fuel_fills f, odometer_readings r WHERE f.id=$3 AND r.id=$4`, otherID, carID, id, meter).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected a moved fill and unchanged withdrawn reading: %v", err)
	}
}
