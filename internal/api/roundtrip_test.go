package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/fuel"
)

// Distinct values on each side of a replacement catch positional mistakes
// even when the reader and writer have the same bug.
func TestFillFields(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	first := createdID(t, h, readingPath, tech, testKey, standalone)
	second := createdID(t, h, readingPath, tech, nextKey, standalone)
	original := `{"vehicle_id":"` + carID + `","odometer_reading_id":"` + first + `",
        "filled_on":"2026-05-01","filled_at":"2026-05-02T02:15:23.123456Z","time_zone":"-07:00",
        "volume":63.1700,"volume_unit":"L","cost":106.3700,"currency":"CAD",
        "partial":true,"fuel_economy_reset":false,"fuel_grade":"premium","station":"East","brand":"West",
        "latitude":1.123456,"longitude":-2.456789,"location_accuracy_m":1.25,"location_source":"example",
        "temperature_c":0.00,"elevation_m":7.75,"payment_source":"synthetic","payment_wallet":"demo",
        "card_present":false,"notes":"original"}`
	edited := `{"vehicle_id":"` + carID + `","odometer_reading_id":"` + second + `",
        "filled_on":"2026-05-02","filled_at":"2026-05-02T12:34:56.654321Z","time_zone":"+01:00",
        "volume":25.0000,"volume_unit":"gal_us","cost":42.5000,"currency":"USD",
        "partial":false,"fuel_economy_reset":true,"fuel_grade":"regular","station":"North","brand":"South",
        "latitude":0.000000,"longitude":3.123456,"location_accuracy_m":2.50,"location_source":"manual",
        "temperature_c":13.12,"elevation_m":0.00,"payment_source":"test","payment_wallet":"check",
        "card_present":true,"notes":"corrected"}`
	id := createdID(t, h, fillPath, tech, fillKey, original)
	url := fillPath + "/" + id
	check := func(input string) string {
		t.Helper()
		// Read the row by column name independently of the store. Normalize
		// the timestamp to the API's UTC spelling and keep exact decimals.
		var row []byte
		err := db.QueryRow(t.Context(), `SELECT
            (to_jsonb(f) - ARRAY['id','added','changed','deleted','added_by','changed_by'])
            || jsonb_build_object('filled_at',to_char(filled_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
            FROM fuel_fills f WHERE id=$1`, id).Scan(&row)
		if err != nil {
			t.Fatal(err)
		}
		res := request(t, h, 200, "GET", url, editor, "", "")
		want := fields(t, []byte(input))
		if len(want) != reflect.TypeFor[fuel.Fill]().NumField() {
			t.Fatal("exercise every fill field")
		}
		for source, data := range map[string][]byte{"PostgreSQL": row, "API": res.Body.Bytes()} {
			got := fields(t, data)
			if len(got) != len(want) {
				t.Errorf("%s returned %d fields, want %d", source, len(got), len(want))
			}
			for name, value := range want {
				if string(got[name]) != string(value) {
					t.Errorf("%s field %s changed", source, name)
				}
			}
		}
		return res.Header().Get("ETag")
	}
	request(t, h, 204, "PUT", url, editor, check(original), edited)
	tag := check(edited)
	history := request(t, h, 200, "GET", fillList, tech, "", "")
	if !strings.Contains(history.Body.String(), `"unit_price":1.7000`) {
		t.Fatal("missing corrected price")
	}
	request(t, h, 204, "PUT", url, editor, tag, minimalFill+"}")
	cleared := request(t, h, 200, "GET", url, tech, "", "")
	if strings.TrimSpace(cleared.Body.String()) != `{"vehicle_id":"`+carID+`","filled_on":"2026-01-01","volume":25.0000,"volume_unit":"L","partial":false,"fuel_economy_reset":false}` {
		t.Fatal("omitted fields survived replacement")
	}
}

func fields(t *testing.T, input []byte) map[string]json.RawMessage {
	t.Helper()
	var result map[string]json.RawMessage
	if err := json.Unmarshal(input, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// These v1 receipts and versions belong to the API at aea8b6a. Reordering
// Go fields can make an old retry conflict or a current edit appear stale.
func TestPreviousFillContract(t *testing.T) {
	t.Parallel()
	h, db, tech, _ := historyFixture(t)
	const input = `{"station":"North","vehicle_id":"` + carID + `","filled_on":"2026-01-01",
        "volume":20.0000,"volume_unit":"L","brand":"South","temperature_c":0.00,
        "card_present":false,"notes":"test","odometer":{"reading":12345.6000,"unit":"mi"}}`
	const oldFill = "00000000-0000-0000-0000-000000000009"
	_, err := db.Exec(t.Context(), `INSERT INTO fuel_fills(id,vehicle_id,filled_on,volume,volume_unit,
        station,brand,temperature_c,card_present,notes)
        VALUES ($1,$2,'2026-01-01',20,'L','North','South',0,false,'test')`, oldFill, carID)
	if err != nil {
		t.Fatal(err)
	}
	const fingerprint = "94ce00349deaa0f069e9eaf80be957f0f45e6d547f8d5cd9f535de70d05eb4da"
	const tag = `"0e9fb651265b1bf1ac9a565f83a9b866c0bd64350fcdd9bb771927dd65194d74"`
	if _, err := db.Exec(t.Context(), `INSERT INTO api_writes(user_id,request_key,request_hash,result_id)
        SELECT id,$1,decode($2,'hex'),$3 FROM users WHERE username='tech'`, fillKey, fingerprint, oldFill); err != nil {
		t.Fatal(err)
	}
	if got := createdID(t, h, fillPath, tech, fillKey, input); got != oldFill {
		t.Fatal("previous purchase was not replayed")
	}
	url := fillPath + "/" + oldFill
	get := request(t, h, 200, "GET", url, tech, "", "")
	if get.Header().Get("ETag") != tag {
		t.Fatal("unchanged record lost its previous ETag")
	}
	request(t, h, 204, "PUT", url, tech, tag, minimalFill+"}")
}
