package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestKeepLastWheelSet(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	// The other vehicle is active. A disposed set cannot replace its last set.
	const original = `{"vehicle_id":"` + otherID + `","name":"Road wheels"}`
	const sold = `{"vehicle_id":"` + otherID + `","name":"Former","disposed_on":"2025-02-01","disposition":"sold"}`
	createdID(t, h, wheelSetsPath, member, workKey(1), sold)
	path := wheelSetsPath + "/" + createdID(t, h, wheelSetsPath, member, workKey(2), original)
	tag := workTag(t, h, path, member)
	for _, body := range []string{sold, `{"name":"Road wheels"}`, strings.Replace(original, otherID, carID, 1)} {
		request(t, h, 422, "PUT", path, member, tag, body)
	}
	request(t, h, 422, "DELETE", path, admin, tag, "")
	spare := wheelSetsPath + "/" + createdID(t, h, wheelSetsPath, member, workKey(3), strings.Replace(original, "Road", "Track", 1))
	request(t, h, 204, "PUT", path, member, tag, strings.Replace(original, otherID, carID, 1))
	request(t, h, 422, "DELETE", spare, admin, workTag(t, h, spare, admin), "")
	request(t, h, 204, "DELETE", path, admin, workTag(t, h, path, admin), "")
}

func TestDisposeWheelSet(t *testing.T) {
	t.Parallel()
	h, _, member, admin := adminFixture(t)
	const details = workVehicle + `"name":"Track","notes":"Boxed","description":"Black alloys","acquired_on":"2025-01-01"`
	set := createdID(t, h, wheelSetsPath, member, workKey(1), details+"}")
	path := wheelSetsPath + "/" + set
	tag := workTag(t, h, path, member)
	a := makeAssembly(t, h, member, 2, "A", set)
	first := wheelSwap(1, wheelMeter(t, h, member, 1, 100), a.fitted("front"))
	first = strings.Replace(first, workVehicle, workVehicle+`"wheel_set_id":"`+set+`",`, 1)
	install := changesPath + "/" + createdID(t, h, changesPath, member, workKey(5), first)
	const sale = details + `,"disposed_on":"2026-01-03","disposition":"sold"}`
	request(t, h, 422, "PUT", path, member, tag, sale)
	end := wheelSwap(3, wheelMeter(t, h, member, 3, 220), `{"position":"front","remove":true}`)
	removal := changesPath + "/" + createdID(t, h, changesPath, member, workKey(6), end)
	request(t, h, 422, "PUT", path, member, tag, strings.Replace(sale, "01-03", "01-02", 1))
	_, previous := equipmentState(t, h, member)
	request(t, h, 204, "PUT", path, member, tag, sale)
	snapshot := request(t, h, 200, "GET", equipmentPath, member, "", "")
	if strings.Contains(snapshot.Body.String(), set) || snapshot.Header().Get("ETag") == previous {
		t.Fatal("disposed set remains in available inventory or its version did not change")
	}
	if got := request(t, h, 200, "GET", path, member, "", ""); strings.TrimSpace(got.Body.String()) != sale {
		t.Fatal("lost the set description, ownership dates or disposition")
	}
	// The tires went with these wheels. Retain the pairing and old periods,
	// including the ability to correct the original checkpoint's notes.
	correction := strings.Replace(first, workVehicle, workVehicle+`"notes":"From log",`, 1)
	request(t, h, 204, "PUT", install, member, workTag(t, h, install, member), correction)
	request(t, h, 422, "DELETE", removal, admin, workTag(t, h, removal, admin), "")
	request(t, h, 422, "POST", changesPath, member, workKey(7), wheelSwap(4, "", a.fitted("front")))
	request(t, h, 422, "POST", wheelsPath, member, workKey(7), `{"name":"B","wheel_set_id":"`+set+`"}`)
	request(t, h, 422, "PUT", wheelsPath+"/"+a.wheel, member, workTag(t, h, wheelsPath+"/"+a.wheel, member), `{"name":"A"}`)
	other := createdID(t, h, wheelsPath, member, workKey(7), `{"name":"Spare"}`)
	request(t, h, 422, "POST", mountingsPath, member, workKey(8), `{"wheel_id":"`+other+`","tire_id":"`+a.tire+`"}`)
	checkMileage(t, h, member, a.tire, "120.0000", false, false)
}

func TestSoldRimsWithRetainedTires(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	const details = workVehicle + `"name":"Track"`
	set := createdID(t, h, wheelSetsPath, member, workKey(1), details+"}")
	a := makeAssembly(t, h, member, 2, "A", set)
	_, tag := equipmentState(t, h, member)
	submitEquipment(t, h, member, tag, 5, 204, `{"action":"dismount","performed_on":"2026-01-02","items":[{"wheel_id":"`+a.wheel+`"}]}`)
	path := wheelSetsPath + "/" + set
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), details+`,"disposed_on":"2026-01-03"}`)
	other := createdID(t, h, wheelsPath, member, workKey(6), `{"name":"Spare"}`)
	const pair = `{"wheel_id":%q,"tire_id":%q,"mounted_on":"2026-01-04"}`
	request(t, h, 422, "POST", mountingsPath, member, workKey(7), fmt.Sprintf(pair, a.wheel, a.tire))
	createdID(t, h, mountingsPath, member, workKey(7), fmt.Sprintf(pair, other, a.tire))
}

func TestWheelSpecifications(t *testing.T) {
	t.Parallel()
	h, _, member, _ := adminFixture(t)
	for _, info := range []string{
		`"acquired_on":"2026-02-01","disposed_on":"2026-01-01"`, `"acquired_on":"2999-01-01"`,
		`"disposed_on":"2999-01-01"`, `"disposition":"sold"`, `"disposed_on":"2026-01-01","disposition":" "`,
	} {
		request(t, h, 422, "POST", wheelSetsPath, member, workKey(1), `{"name":"Road",`+info+"}")
	}
	for _, spec := range []string{
		`"diameter_in":0`, `"width_in":-1`, `"diameter_in":10000`, `"width_in":1.00001`,
		`"offset_mm":-10000`, `"offset_mm":0.00001`, `"preferred_position":"Rear left"`,
	} {
		request(t, h, 422, "POST", wheelsPath, member, workKey(1), `{"name":"Rim",`+spec+"}")
	}
	const rim = `{"name":"Rim","size_designation":"17x7.5J","diameter_in":17,"width_in":7.50,"offset_mm":0.00}`
	path := wheelsPath + "/" + createdID(t, h, wheelsPath, member, workKey(1), rim)
	for _, offset := range []string{"0.00", "-20.5", "35", "0"} {
		body := strings.Replace(rim, "0.00", offset, 1)
		request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), body)
		got := request(t, h, 200, "GET", path, member, "", "").Body.String()
		if strings.TrimSpace(got) != body || !strings.Contains(request(t, h, 200, "GET", wheelsPath, member, "", "").Body.String(), body[1:]) {
			t.Fatal("lost wheel markings, signed offset or decimal scale")
		}
	}
}
