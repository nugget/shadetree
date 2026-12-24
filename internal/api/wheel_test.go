package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	wheelSetsPath     = "/api/v1/wheel-sets"
	wheelsPath        = "/api/v1/wheels"
	tiresPath         = "/api/v1/tires"
	mountingsPath     = "/api/v1/tire-mountings"
	changesPath       = "/api/v1/wheel-changes"
	mileagePath       = "/api/v1/tire-mileage"
	wheelHistory      = fleetPath + "/" + carID + "/wheel-changes"
	installationsPath = fleetPath + "/" + carID + "/wheel-installations"
)

type assembly struct{ wheel, tire, mount string }

func (a assembly) fitted(position string) string {
	return fmt.Sprintf(`{"position":%q,"wheel_id":%q,"tire_mounting_id":%q}`, position, a.wheel, a.mount)
}

func makeAssembly(t *testing.T, h http.Handler, token string, key int, name, set string) assembly {
	t.Helper()
	item := `{"name":"` + name + `"`
	group := ""
	if set != "" {
		group = `,"wheel_set_id":"` + set + `"`
	}
	rim := createdID(t, h, wheelsPath, token, workKey(key), item+group+`,"size_designation":"18x9"}`)
	tire := createdID(t, h, tiresPath, token, workKey(key+1), item+`,"size_designation":"245/40R18","tin":"example"}`)
	mounting := createdID(t, h, mountingsPath, token, workKey(key+2), `{"wheel_id":"`+rim+`","tire_id":"`+tire+`","mounted_on":"2026-01-01"}`)
	return assembly{rim, tire, mounting}
}

func wheelSwap(day int, reading string, positions ...string) string {
	meter := ""
	if reading != "" {
		meter = `,"odometer_reading_id":"` + reading + `"`
	}
	return workVehicle + fmt.Sprintf(`"performed_on":"2026-01-%02d"%s,"positions":[%s]}`, day, meter, strings.Join(positions, ","))
}

func wheelMeter(t *testing.T, h http.Handler, member string, day, miles int) string {
	t.Helper()
	return createdID(t, h, readingPath, member, workKey(200+day), workVehicle+fmt.Sprintf(`"observed_on":"2026-01-%02d","reading":%d,"unit":"mi"}`, day, miles))
}

func checkMileage(t *testing.T, h http.Handler, token, tire, miles string, incomplete, installed bool) {
	t.Helper()
	var list tireMileageResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", mileagePath, token, "", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, m := range list.Mileage {
		if m.TireID.String() != tire {
			continue
		}
		got := ""
		if m.KnownMiles != nil {
			n, err := m.KnownMiles.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			got = string(n)
		}
		if got != miles || m.Incomplete != incomplete || m.Installed != installed || (m.KnownKM == nil) != (miles == "") {
			t.Fatalf("miles %q incomplete %v installed %v, want %q %v %v", got, m.Incomplete, m.Installed, miles, incomplete, installed)
		}
		return
	}
	t.Fatal("missing tire mileage")
}

func TestWheelMileage(t *testing.T) {
	t.Parallel()
	h, db, member, admin := adminFixture(t)
	street := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Street"}`)
	track := createdID(t, h, wheelSetsPath, member, workKey(2), `{"name":"Track"}`)
	left := makeAssembly(t, h, member, 10, "Left", street)
	right := makeAssembly(t, h, member, 20, "Right", street)
	slick := makeAssembly(t, h, member, 30, "Track", track)
	checkMileage(t, h, member, left.tire, "", true, false)
	meter := wheelMeter(t, h, member, 1, 1000)
	first := wheelSwap(1, meter, left.fitted("left_front"), right.fitted("right_front"))
	first = strings.Replace(first, workVehicle, workVehicle+`"wheel_set_id":"`+street+`","performed_at":"2026-01-01T23:00:00-06:00",`, 1)
	start := createdID(t, h, changesPath, member, workKey(41), first)
	checkMileage(t, h, member, left.tire, "", true, true)
	second := wheelMeter(t, h, member, 2, 1100)
	checkMileage(t, h, member, left.tire, "100.0000", false, true)
	rotate := wheelSwap(2, second, left.fitted("right_front"), right.fitted("left_front"))
	rotation := createdID(t, h, changesPath, member, workKey(42), rotate)
	if createdID(t, h, changesPath, member, workKey(41), first) != start {
		t.Fatal("lost retry receipt")
	}
	third := wheelMeter(t, h, member, 3, 1200)
	trackDay := wheelSwap(3, third, slick.fitted("right_front"))
	swap := createdID(t, h, changesPath, member, workKey(43), trackDay)
	fourth := wheelMeter(t, h, member, 4, 1250)
	checkMileage(t, h, member, left.tire, "200.0000", false, false)
	checkMileage(t, h, member, right.tire, "250.0000", false, true)
	checkMileage(t, h, member, slick.tire, "50.0000", false, true)
	back := wheelSwap(4, fourth, left.fitted("right_front"))
	backID := createdID(t, h, changesPath, member, workKey(44), back)
	wheelMeter(t, h, member, 5, 1300)
	checkMileage(t, h, member, left.tire, "250.0000", false, true)
	checkMileage(t, h, member, right.tire, "300.0000", false, true)
	checkMileage(t, h, member, slick.tire, "50.0000", false, false)
	changes := request(t, h, 200, "GET", wheelHistory, member, "", "")
	var history wheelChangesResponse
	if err := json.Unmarshal(changes.Body.Bytes(), &history); err != nil || len(history.Changes) != 4 || history.Changes[0].ID.String() != backID || history.Changes[3].TimeZone == nil || *history.Changes[3].TimeZone != "-06:00" {
		t.Fatalf("wheel history: %s, %v", changes.Body, err)
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT count(*)=1 FROM wheel_installations i JOIN wheel_changes c ON c.id=i.installed_change_id
        WHERE c.id=$1 AND c.odometer_reading_id=$2 AND c.wheel_set_id=$3 AND i.position='left_front'
        AND i.wheel_id=$4 AND i.tire_mounting_id=$5 AND i.removed_change_id=$6 AND i.added_by=c.added_by`, start, meter, street, left.wheel, left.mount, rotation).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("incorrect installation: %v", err)
	}
	installs := request(t, h, 200, "GET", installationsPath, member, "", "")
	if strings.Count(installs.Body.String(), `"installed":true`) != 2 || !strings.Contains(installs.Body.String(), `"distance_km":160.9344000000`) {
		t.Fatalf("installation history: %s", installs.Body)
	}
	for _, url := range []string{changesPath + "/" + swap, readingPath + "/" + meter, tiresPath + "/" + left.tire, mountingsPath + "/" + left.mount, wheelsPath + "/" + left.wheel, wheelSetsPath + "/" + street} {
		request(t, h, 422, "DELETE", url, admin, workTag(t, h, url, member), "")
	}
	path := changesPath + "/" + backID
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, member), "")
	checkMileage(t, h, member, left.tire, "200.0000", false, false)
	checkMileage(t, h, member, slick.tire, "100.0000", false, true)
	request(t, h, 404, "GET", path, member, "", "")
	if createdID(t, h, changesPath, member, workKey(44), back) != backID {
		t.Fatal("withdrawal lost receipt")
	}
}

func TestTireReplacement(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	a := makeAssembly(t, h, member, 1, "Street", "")
	file := sendFile(t, h, 201, member, workKey(11), "file", "receipt")
	prefix := `{"media_id":"` + file + `",`
	direct := prefix + `"tire_id":"` + a.tire + `"}`
	via := prefix + `"tire_mounting_id":"` + a.mount + `"}`
	link := attachmentPath + "/" + createdID(t, h, attachmentPath, member, workKey(4), direct)
	createdID(t, h, attachmentPath, member, workKey(5), via)
	request(t, h, 422, "PUT", link, member, workTag(t, h, link, member), via)
	evidence := func(path string, count int) {
		t.Helper()
		list := request(t, h, 200, "GET", path+"/media-attachments", member, "", "")
		if strings.Count(list.Body.String(), file) != count {
			t.Fatalf("expected %d links on %s, got %s", count, path, list.Body)
		}
	}
	car := fleetPath + "/" + carID
	evidence(tiresPath+"/"+a.tire, 2)
	evidence(car, 0)
	vehicle := func() string {
		return request(t, h, 200, "GET", mediaPath+"/"+file, member, "", "").Header().Get("X-Shadetree-Vehicle-ID")
	}
	if vehicle() != "" {
		t.Fatal("uninstalled tire selected a vehicle")
	}
	start := wheelMeter(t, h, member, 1, 100)
	createdID(t, h, changesPath, member, workKey(6), wheelSwap(1, start, a.fitted("left_front")))
	evidence(car, 2)
	if vehicle() != carID {
		t.Fatal("installed tire and mounting did not select their vehicle")
	}
	newTire := createdID(t, h, tiresPath, member, workKey(7), `{"name":"Replacement"}`)
	pairing := `{"wheel_id":"` + a.wheel + `","tire_id":"` + newTire + `","mounted_on":"2026-01-03"}`
	p := mountingsPath + "/" + a.mount
	tag := workTag(t, h, p, member)
	closeMount := `{"wheel_id":"` + a.wheel + `","tire_id":"` + a.tire + `","mounted_on":"2026-01-01","dismounted_on":"2026-01-03"}`
	request(t, h, 422, "PUT", p, member, tag, closeMount)
	request(t, h, 422, "PUT", p, member, tag, pairing)
	request(t, h, 422, "POST", mountingsPath, member, workKey(8), pairing)
	end := wheelMeter(t, h, member, 3, 200)
	removal := wheelSwap(3, end, `{"position":"left_front","remove":true}`)
	removed := changesPath + "/" + createdID(t, h, changesPath, member, workKey(9), removal)
	if !strings.Contains(request(t, h, 200, "GET", removed, member, "", "").Body.String(), `"remove":true`) {
		t.Fatal("lost removal")
	}
	request(t, h, 204, "PUT", p, member, tag, closeMount)
	request(t, h, 412, "PUT", p, member, tag, closeMount)
	request(t, h, 422, "DELETE", removed, admin, workTag(t, h, removed, admin), "")
	request(t, h, 422, "POST", mountingsPath, member, workKey(8), strings.Replace(pairing, "01-03", "01-02", 1))
	newMount := createdID(t, h, mountingsPath, member, workKey(8), pairing)
	next := assembly{a.wheel, newTire, newMount}
	createdID(t, h, changesPath, member, workKey(10), wheelSwap(3, end, next.fitted("left_front")))
	retired := tiresPath + "/" + a.tire
	request(t, h, 204, "PUT", retired, member, workTag(t, h, retired, member), `{"name":"Street","retired_on":"2026-01-03"}`)
	wheelMeter(t, h, member, 4, 240)
	checkMileage(t, h, member, a.tire, "100.0000", false, false)
	checkMileage(t, h, member, newTire, "40.0000", false, true)
	evidence(car, 2)
	evidence(tiresPath+"/"+newTire, 0)
	request(t, h, 204, "DELETE", link, admin, workTag(t, h, link, admin), "")
	evidence(tiresPath+"/"+a.tire, 1)
	evidence(car, 1)
}

func TestWheelCorrections(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	a := makeAssembly(t, h, member, 1, "Street", "")
	b := makeAssembly(t, h, member, 4, "Track", "")
	first := wheelSwap(2, "", a.fitted("left_rear"))
	path := changesPath + "/" + createdID(t, h, changesPath, member, workKey(7), first)
	tag := workTag(t, h, path, member)
	invalid := wheelSwap(3, "", b.fitted("left_rear"), strings.Replace(a.fitted("right_rear"), a.mount, b.mount, 1))
	for _, body := range []string{
		invalid, wheelSwap(1, "", b.fitted("left_rear")),
		wheelSwap(3, "", a.fitted("right_rear")), wheelSwap(3, "", `{"position":"left_front","remove":true}`),
		wheelSwap(3, "", `{"position":"left_rear","wheel_id":"`+b.wheel+`"}`),
	} {
		request(t, h, 422, "POST", changesPath, member, workKey(8), body)
	}
	request(t, h, 422, "PUT", path, member, tag, invalid)
	checkMileage(t, h, member, a.tire, "", true, true)
	checkMileage(t, h, member, b.tire, "", true, false)
	meter := wheelMeter(t, h, member, 2, 100)
	corrected := wheelSwap(2, meter, b.fitted("left_rear"))
	request(t, h, 204, "PUT", path, member, tag, corrected)
	request(t, h, 412, "PUT", path, member, tag, first)
	request(t, h, 412, "DELETE", path, admin, tag, "")
	checkMileage(t, h, member, a.tire, "", true, false)
	second := wheelMeter(t, h, member, 3, 125)
	createdID(t, h, changesPath, member, workKey(8), wheelSwap(3, second, a.fitted("left_rear")))
	checkMileage(t, h, member, b.tire, "25.0000", false, false)
	tag = workTag(t, h, path, member)
	request(t, h, 422, "PUT", path, member, tag, first)
	request(t, h, 422, "PUT", path, member, tag, wheelSwap(4, meter, b.fitted("left_rear")))
	request(t, h, 204, "PUT", path, member, tag, wheelSwap(2, "", b.fitted("left_rear")))
	checkMileage(t, h, member, b.tire, "", true, false)
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), corrected)
	createdID(t, h, changesPath, member, workKey(9), wheelSwap(4, "", b.fitted("left_rear")))
	checkMileage(t, h, member, b.tire, "25.0000", true, true)
}

func TestWheelService(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	service := createdID(t, h, servicesPath, member, workKey(1), `{"name":"Fit tires"}`)
	visit := simpleVisit + `,"completed_on":"2026-01-01"`
	job := createdID(t, h, workPath, member, workKey(2), visit+`,"services":[{"service_id":"`+service+`"}]}`)
	var list creditsResponse
	if err := json.Unmarshal(request(t, h, 200, "GET", creditList, member, "", "").Body.Bytes(), &list); err != nil || len(list.Credits) != 1 {
		t.Fatalf("expected one credit: %v", err)
	}
	link := list.Credits[0].WorkRecordServiceID.String()
	a := makeAssembly(t, h, member, 3, "Street", "")
	mounting := mountingsPath + "/" + a.mount
	plain := `{"wheel_id":"` + a.wheel + `","tire_id":"` + a.tire + `"}`
	request(t, h, 204, "PUT", mounting, member, workTag(t, h, mounting, member), strings.Replace(plain, "}", `,"work_record_service_id":"`+link+`"}`, 1))
	path := workPath + "/" + job
	tag := workTag(t, h, path, member)
	blocked := func() {
		t.Helper()
		request(t, h, 422, "PUT", path, member, tag, visit+`,"services":[]}`)
		request(t, h, 422, "DELETE", path, admin, tag, "")
	}
	blocked()
	plainChange := wheelSwap(2, "", a.fitted("left_front"))
	change := strings.Replace(plainChange, workVehicle, workVehicle+`"work_record_id":"`+job+`","service_id":"`+service+`",`, 1)
	request(t, h, 422, "POST", changesPath, member, workKey(6), strings.Replace(change, service, carID, 1))
	changed := changesPath + "/" + createdID(t, h, changesPath, member, workKey(6), change)
	file := sendFile(t, h, 201, member, workKey(7), "file", thumbnailPNG(t))
	createdID(t, h, attachmentPath, member, workKey(8), `{"media_id":"`+file+`","tire_mounting_id":"`+a.mount+`"}`)
	for route, id := range map[string]string{"wheel-changes": a.wheel, "tire-mountings": a.mount, "media-attachments": file} {
		if !strings.Contains(request(t, h, 200, "GET", path+"/"+route, member, "", "").Body.String(), id) {
			t.Errorf("missing service link on %s", route)
		}
	}
	request(t, h, 204, "PUT", mounting, member, workTag(t, h, mounting, member), plain)
	blocked()
	request(t, h, 204, "PUT", changed, member, workTag(t, h, changed, member), plainChange)
	request(t, h, 204, "PUT", path, member, tag, visit+`,"services":[]}`)
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
}

func TestWheelExamples(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	paths := readReference(t).Paths
	replacements := []string{paths["/vehicles/{id}"]["get"].example("path", "id"), carID}
	example := func(op operation) string {
		return strings.NewReplacer(replacements...).Replace(op.RequestBody.Content["application/json"].Example.String())
	}
	var resources []string
	for _, name := range []string{"/wheel-sets", "/wheels", "/tires", "/tire-mountings", "/wheel-changes"} {
		post := paths[name]["post"]
		id := createdID(t, h, "/api/v1"+name, member, post.example("header", "Idempotency-Key"), example(post))
		detail := paths[name+"/{id}"]
		replacements = append(replacements, detail["get"].example("path", "id"), id)
		path := "/api/v1" + name + "/" + id
		resources = append(resources, path)
		request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), example(detail["put"]))
		list := "/api/v1" + name
		if name == "/wheel-changes" {
			list = wheelHistory
		}
		if !strings.Contains(request(t, h, 200, "GET", list, member, "", "").Body.String(), id) {
			t.Fatalf("missing entry in %s", list)
		}
	}
	for i := len(resources) - 1; i >= 0; i-- {
		path := resources[i]
		tag := workTag(t, h, path, member)
		request(t, h, 403, "DELETE", path, member, tag, "")
		request(t, h, 204, "DELETE", path, admin, tag, "")
		request(t, h, 404, "GET", path, member, "", "")
	}
}

func TestWheelDistanceEvidence(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	set := createdID(t, h, wheelSetsPath, member, workKey(1), `{"name":"Track"}`)
	a := makeAssembly(t, h, member, 2, "Street", "")
	start := wheelMeter(t, h, member, 1, 100)
	body := wheelSwap(1, start, a.fitted("left_front"))
	path := changesPath + "/" + createdID(t, h, changesPath, member, workKey(5), body)
	otherSet := strings.Replace(body, workVehicle, workVehicle+`"wheel_set_id":"`+set+`",`, 1)
	request(t, h, 422, "PUT", path, member, workTag(t, h, path, member), otherSet)
	// The latest reading initially goes backwards. Two untimed
	// readings on a later day then leave the open period ambiguous.
	wheelMeter(t, h, member, 2, 99)
	checkMileage(t, h, member, a.tire, "", true, true)
	metric := createdID(t, h, readingPath, member, workKey(6), workVehicle+`"observed_on":"2026-01-03","reading":201.1680,"unit":"km"}`)
	checkMileage(t, h, member, a.tire, "25.0000", false, true)
	duplicate := readingPath + "/" + wheelMeter(t, h, member, 3, 126)
	checkMileage(t, h, member, a.tire, "", true, true)
	request(t, h, 204, "DELETE", duplicate, admin, workTag(t, h, duplicate, admin), "")
	checkMileage(t, h, member, a.tire, "25.0000", false, true)
	// Reusing a known endpoint for a same-day removal records zero.
	createdID(t, h, changesPath, member, workKey(7), wheelSwap(3, metric, a.fitted("right_front"), `{"position":"left_front","remove":true}`))
	createdID(t, h, changesPath, member, workKey(8), wheelSwap(3, metric, `{"position":"right_front","remove":true}`))
	checkMileage(t, h, member, a.tire, "25.0000", false, false)
	if !strings.Contains(request(t, h, 200, "GET", installationsPath, member, "", "").Body.String(), `"distance_km":0.0000000000`) {
		t.Fatal("lost measured zero distance")
	}
}
