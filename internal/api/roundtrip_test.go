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
	if !strings.Contains(history.Body.String(), `"odometer_reading":{"vehicle_id":"`+carID+`","observed_on":"2026-01-01"`) {
		t.Fatal("linked observation lost its independent date")
	}
	request(t, h, 204, "PUT", url, editor, tag, minimalFill+"}")
	if strings.Contains(request(t, h, 200, "GET", fillList, tech, "", "").Body.String(), "odometer_reading") {
		t.Fatal("history retained an unlinked reading")
	}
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

// Verify a connected set of records using public edits and an independent
// view of each named column. IDs, original bytes and calculated fields are
// outside the replacement bodies.
func TestArchiveReplacements(t *testing.T) {
	t.Parallel()
	h, db, tech, editor := historyFixture(t)
	start := createdID(t, h, readingPath, tech, testKey, standalone)
	end := createdID(t, h, readingPath, tech, nextKey, standalone)
	expense := createdID(t, h, expensePath, tech, workKey(30), workVehicle+`"incurred_on":"2026-05-01","description":"Coverage"}`)
	file := sendFile(t, h, 201, tech, fillKey, "file", "original")
	target := `{"media_id":"` + file + `","odometer_reading_id":"` + end + `"`
	link := createdID(t, h, attachmentPath, editor, testKey, target+"}")
	for _, tc := range []struct{ path, id, input, query string }{
		{fleetPath, carID, `{"display_name":"Example","vehicle_type":"car","make":"Manufacturer","model":"Sample","trim":"Sport",
            "model_year":2021,"vin":"synthetic","manufacturer_serial":"demo","first_in_service_on":"2021-04-01",
            "notes":"corrected","acquired_on":"2025-12-01","odometer_in_id":"` + start + `","retired_on":"2026-05-31",
            "odometer_out_id":"` + end + `","plate":"example","odometer_unit":"mi","generation_code":"S2",
            "build_year":2020,"build_month":12,"paint_name":"Ocean blue","paint_code":"031","displacement_cc":1998,
            "front_tire_pressure":32.50,"rear_tire_pressure":36,"tire_pressure_unit":"psi","tire_pressure_source":"Door label"}`,
			"SELECT to_jsonb(v) FROM vehicles v WHERE id=$1"},
		{readingPath, end, `{"vehicle_id":"` + carID + `","observed_on":"2026-05-31","reading":54321.1234,
            "unit":"km","observed_at":"2026-05-31T12:00:00.123456Z","time_zone":"UTC"}`,
			`SELECT to_jsonb(r) || jsonb_build_object('observed_at',to_char(observed_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
                FROM odometer_readings r WHERE id=$1`},
		{expensePath, expense, workVehicle + `"incurred_on":"2026-05-31","description":"Extended coverage","category":"Warranty","vendor":"Example Club",
            "cost":421.3400,"currency":"CAD","expected":true,"card_present":false,"payment_source":"Account","payment_wallet":"Wallet","notes":"corrected"}`,
			"SELECT to_jsonb(e) FROM expenses e WHERE id=$1"},
		{mediaPath, file, `{"content_type":"text/plain","original_filename":"example.txt","source":"sample","source_reference":"entry"}`,
			"SELECT to_jsonb(m) FROM media m WHERE id=$1 AND content='original'"},
		{attachmentPath, link, target + `,"caption":"corrected"}`,
			"SELECT to_jsonb(a) FROM media_attachments a WHERE id=$1"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			url := tc.path + "/" + tc.id
			tag := request(t, h, 200, "GET", url, tech, "", "").Header().Get("ETag")
			request(t, h, 204, "PUT", url, editor, tag, tc.input)
			var row []byte
			if err := db.QueryRow(t.Context(), tc.query, tc.id).Scan(&row); err != nil {
				t.Fatal(err)
			}
			result := request(t, h, 200, "GET", url, tech, "", "")
			saved, returned := fields(t, row), fields(t, result.Body.Bytes())
			for name, v := range fields(t, []byte(tc.input)) {
				if string(saved[name]) != string(v) || string(returned[name]) != string(v) {
					t.Errorf("%s changed on round trip", name)
				}
			}
		})
	}
}

// The receipt hashes and ETags match the v1 API at 802315e and, for work, 05d2a63.
// Replay them without regenerating either value from today's structs.
func TestPreviousRecordContracts(t *testing.T) {
	t.Parallel()
	h, db, tech, _ := historyFixture(t)
	ctx := t.Context()
	const (
		car   = "00000000-0000-0000-0000-000000000010"
		meter = "00000000-0000-0000-0000-000000000011"
		file  = "00000000-0000-0000-0000-000000000012"
		link  = "00000000-0000-0000-0000-000000000013"
		visit = "00000000-0000-0000-0000-000000000014"
		event = "00000000-0000-0000-0000-000000000015"
	)
	upload := []string{"file", "archive", "content_type", "text/plain", "original_filename", "receipt.txt", "source", "scanner", "source_reference", "item-1"}
	_, err := db.Exec(ctx, `INSERT INTO vehicles(id,display_name,vehicle_type,make,model,trim,model_year,vin,
		manufacturer_serial,first_in_service_on,notes,acquired_on,retired_on,plate,odometer_unit)
		VALUES ($1,'Example','car','Demo','Sample','Sport',2021,'synthetic','demo','2021-04-01','test',
			'2022-01-01','2026-05-31','sample','mi')`, car)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO odometer_readings(id,vehicle_id,observed_on,reading,unit,observed_at,time_zone)
		VALUES ($1,$2,'2026-01-01',12.34,'mi','2026-01-01 18:00:00Z','UTC')`, meter, car)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO media(id,content,content_type,original_filename,source,source_reference)
		VALUES ($1,'archive','text/plain','receipt.txt','scanner','item-1')`, file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO media_attachments(id,media_id,odometer_reading_id,caption)
		VALUES ($1,$2,$3,'Meter')`, link, file, meter)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `INSERT INTO work_records(id,vehicle_id,provider_kind,summary,invoice_number,cost,currency,work_kind,expected)
        VALUES ($1,$2,'external','Inspection','00042',85.25,'USD','maintenance',false)`, visit, car)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `WITH trip AS (INSERT INTO events(id,kind,name,started_on,notes)
        VALUES ($1,'road_trip','Test trip','2026-01-01','Source') RETURNING id),
        car AS (INSERT INTO event_vehicles(event_id,vehicle_id) SELECT id,$2 FROM trip RETURNING event_id,vehicle_id)
        INSERT INTO event_odometer_readings(event_id,vehicle_id,odometer_reading_id,role) SELECT event_id,vehicle_id,$3,'start' FROM car`, event, car, meter)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ route, id, input, hash, etag string }{
		{eventsPath, event, `{"vehicles":[{"vehicle_id":"` + car + `","odometer_readings":[{"odometer_reading_id":"` + meter + `","role":"start"}]}],"kind":"road_trip","name":"Test trip","started_on":"2026-01-01","notes":"Source"}`,
			"10996684734e02e5ba72d3c45c10c0f1dacc627137f8335063af724de1237e18", `"e9e69a04cdf9d62cf7d4fc7082e64ba2c3d8b38ac79a7f9046ae440b6a80154c"`},
		{workPath, visit, `{"vehicle_id":"00000000-0000-0000-0000-000000000010","provider_kind":"external","summary":"Inspection","invoice_number":"00042","cost":85.2500,"currency":"USD","work_kind":"maintenance","expected":false}`,
			"469a32f5c74398c3007278473863da2f9809ff2e59f4885dd61ec66bbcd2cd68",
			`"8c9f808b60563f4ccca2111b55ee2f4c1bb24191d9f87631fd05844fc980ef33"`},
		{fleetPath, car, `{"display_name":"Example","vehicle_type":"car","model":"Sample","make":"Demo",
			"trim":"Sport","model_year":2021,"vin":"synthetic","manufacturer_serial":"demo","first_in_service_on":"2021-04-01",
			"notes":"test","acquired_on":"2022-01-01","retired_on":"2026-05-31","plate":"sample","odometer_unit":"mi"}`,
			"19245167915b4515085c77f3e8b6b5b54aa5ae0a64cf8e909ca114534d16061a",
			`"30e6835f14f6e73a9d069d76e53f7fa85dc304b27584f7fbd71fabba33fef7c4"`},
		{readingPath, meter, `{"observed_on":"2026-01-01","vehicle_id":"` + car + `","reading":12.3400,"unit":"mi","observed_at":"2026-01-01T18:00:00Z","time_zone":"UTC"}`,
			"a1c034058bcd2ecf86a77b06a8fc648436a41acf56401342e9e8e405099a8027",
			`"e2dea081a68b1b6d0aace1dc52e6db579ff90125e73fb68e7d8e8362b3be8938"`},
		{mediaPath, file, "",
			"047fde20f841c2659f73722d0db3cc826c0d7c6b5a7132ace7db9369294217f7",
			`"32b51ff52c29b06b56360c3c4464cb4c8a95b5baa4832cbb8cfa45cacf301e77"`},
		{attachmentPath, link, `{"caption":"Meter","media_id":"` + file + `","odometer_reading_id":"` + meter + `"}`,
			"26e2505113f649c6cc3e8d0e1a50ee8db11da3ef66a031b04ad7f629c8f241a0",
			`"7daf80b41348be4659a4cf91da248be22b5ef1b013556df18f2fb0b1e25aa0e0"`},
	} {
		if _, err := db.Exec(ctx, `INSERT INTO api_writes(user_id,request_key,request_hash,result_id)
			SELECT id,$1,decode($2,'hex'),$1 FROM users WHERE username='tech'`, tc.id, tc.hash); err != nil {
			t.Fatal(err)
		}
		var got string
		if tc.route == mediaPath {
			got = sendFile(t, h, 201, tech, tc.id, upload...)
		} else {
			got = createdID(t, h, tc.route, tech, tc.id, tc.input)
		}
		if got != tc.id {
			t.Fatalf("%s lost its receipt", tc.route)
		}
		read := request(t, h, 200, "GET", tc.route+"/"+tc.id, tech, "", "")
		if read.Header().Get("ETag") != tc.etag {
			t.Errorf("%s lost its previous ETag", tc.route)
		}
	}
}
