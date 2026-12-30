package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestPopulateEmptyWheelSet(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	setID := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Road wheels","notes":"Keep this note","acquired_on":"2025-01-01"}`)
	path := wheelSetsPath + "/" + setID
	_, stale := equipmentState(t, h, member)
	request(t, h, 204, "PUT", path, member, workTag(t, h, path, member), workVehicle+`"name":"Road wheels","notes":"Keep this note","acquired_on":"2025-01-02"}`)
	create := fmt.Sprintf(`{"action":"create","wheel_set_id":%q,"set_name":"Street","set_description":"Silver alloys","items":[
		{"wheel_name":"A","position":"front","diameter_in":17.0,"width_in":7.50,"offset_mm":0,"tire_name":"Road",
		 "starting_distance":100.00,"starting_distance_unit":"km","starting_distance_source":"Prior log"},
		{"wheel_name":"B","position":"rear","diameter_in":18,"offset_mm":-12.5,"tire_name":"Road"}]}`, setID)
	submitEquipment(t, h, member, stale, 2, 412, create)
	_, version := equipmentState(t, h, member)
	submitEquipment(t, h, member, version, 2, 204, create)
	stored, next := equipmentState(t, h, member)
	if len(stored) != 2 || stored[0].Position != nil || stored[0].WheelSetID.String() != setID || stored[1].WheelSetID.String() != setID {
		t.Fatal("expected both wheels in the original stored set")
	}
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM wheel_sets WHERE vehicle_id=$2)=1
		AND name='Street' AND description='Silver alloys' AND acquired_on='2025-01-02' AND notes='Keep this note'
		FROM wheel_sets WHERE id=$1`, setID, carID).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("changed set identity or metadata", err)
	}
	body := request(t, h, 200, "GET", equipmentPath, member, "", "").Body.String()
	for _, field := range []string{`"diameter_in":17.0`, `"width_in":7.50`, `"offset_mm":0`, `"offset_mm":-12.5`, `"preferred_position":"front"`} {
		if !strings.Contains(body, field) {
			t.Fatalf("equipment lost %s", field)
		}
	}
	checkMileage(t, h, member, stored[0].TireID.String(), "62.1371", false, false)
	submitEquipment(t, h, member, version, 2, 204, create)
	submitEquipment(t, h, member, next, 3, 422, create)
	install := fmt.Sprintf(`{"action":"install","wheel_set_id":%q,"performed_on":"2026-01-01","reading":100,"unit":"mi"}`, setID)
	submitEquipment(t, h, member, next, 3, 204, install)
	fitted, tag := equipmentState(t, h, member)
	if *fitted[0].Position != "front" || *fitted[1].Position != "rear" || *fitted[0].TireMountingID != *stored[0].TireMountingID {
		t.Fatal("initial installation lost preferred layout or mounting")
	}

	// A later rotation must supersede the original preferred positions.
	a := assembly{wheel: fitted[0].WheelID.String(), mount: fitted[0].TireMountingID.String()}
	b := assembly{wheel: fitted[1].WheelID.String(), mount: fitted[1].TireMountingID.String()}
	createdID(t, h, changesPath, member, workKey(4), wheelSwap(2, "", a.fitted("rear"), b.fitted("front")))
	remove := fmt.Sprintf(`{"action":"remove","performed_on":"2026-01-03","items":[{"wheel_id":%q},{"wheel_id":%q}]}`, a.wheel, b.wheel)
	submitEquipment(t, h, member, tag, 5, 412, remove)
	_, tag = equipmentState(t, h, member)
	submitEquipment(t, h, member, tag, 5, 204, remove)
	_, tag = equipmentState(t, h, member)
	submitEquipment(t, h, member, next, 3, 204, install)
	submitEquipment(t, h, member, tag, 6, 204, strings.Replace(install, "2026-01-01", "2026-01-04", 1))
	fitted, _ = equipmentState(t, h, member)
	if *fitted[0].Position != "rear" || *fitted[1].Position != "front" || *fitted[1].TireMountingID != *stored[1].TireMountingID {
		t.Fatal("reinstallation lost last positions or mounting")
	}
}

func TestInstallSetRequiresUnambiguousPositions(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	id := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Winter"}`)
	a := makeAssembly(t, h, member, 2, "A", id)
	b := makeAssembly(t, h, member, 5, "B", id)
	install := fmt.Sprintf(`{"action":"install","wheel_set_id":%q,"performed_on":"2026-01-04"}`, id)
	_, tag := equipmentState(t, h, member)
	submitEquipment(t, h, member, tag, 8, 422, install)
	createdID(t, h, changesPath, member, workKey(9), wheelSwap(1, "", a.fitted("front")))
	createdID(t, h, changesPath, member, workKey(10), wheelSwap(2, "", b.fitted("front")))
	createdID(t, h, changesPath, member, workKey(11), wheelSwap(3, "", `{"position":"front","remove":true}`))
	_, tag = equipmentState(t, h, member)
	submitEquipment(t, h, member, tag, 8, 422, install)
	positions := fmt.Sprintf(`"items":[{"wheel_id":%q,"position":"front"},{"wheel_id":%q,"position":"rear"}]`, a.wheel, b.wheel)
	submitEquipment(t, h, member, tag, 8, 422, strings.TrimSuffix(install, "}")+","+positions+"}")
	submitEquipment(t, h, member, tag, 8, 204, `{"action":"install","performed_on":"2026-01-04",`+positions+"}")
}

func TestInstallNewWheelsInEmptySet(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	id := createdID(t, h, wheelSetsPath, member, workKey(1), workVehicle+`"name":"Road wheels"}`)
	_, version := equipmentState(t, h, member)
	create := fmt.Sprintf(`{"action":"create","wheel_set_id":%q,"acquired_on":"2025-01-01","performed_on":"2026-01-01",
		"mounted_on":"2026-01-01","items":[{"wheel_name":"A","position":"front","tire_name":"Street"}]}`, id)
	// The mounting fails after updating the set. The original version must still work.
	submitEquipment(t, h, member, version, 2, 422, strings.Replace(create, `"mounted_on":"2026-01-01"`, `"mounted_on":"2026-01-02"`, 1))
	submitEquipment(t, h, member, version, 2, 204, create)
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT count(*)=1 FROM wheel_changes c
		JOIN wheel_installations i ON i.installed_change_id=c.id
		JOIN wheels w ON w.id=i.wheel_id AND w.wheel_set_id=c.wheel_set_id
		JOIN wheel_sets s ON s.id=c.wheel_set_id
		WHERE s.id=$1 AND s.name='Road wheels' AND s.acquired_on='2025-01-01' AND i.tire_mounting_id IS NOT NULL`, id).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("missing installation on the existing set", err)
	}
}

func TestCreateEquipmentSelection(t *testing.T) {
	t.Parallel()
	h, _, member, _ := historyFixture(t)
	other := createdID(t, h, wheelSetsPath, member, workKey(1), `{"vehicle_id":"`+otherID+`","name":"Other"}`)
	retired := createdID(t, h, wheelSetsPath, member, workKey(2), workVehicle+`"name":"Retired wheels"}`)
	createdID(t, h, wheelsPath, member, workKey(3), `{"wheel_set_id":"`+retired+`","name":"Old","retired_on":"2025-01-01"}`)
	_, version := equipmentState(t, h, member)
	for _, id := range []string{other, retired, workKey(99)} {
		submitEquipment(t, h, member, version, 4, 422, fmt.Sprintf(`{"action":"create","wheel_set_id":%q,"items":[{"wheel_name":"A"}]}`, id))
	}
	for _, details := range []string{
		`"diameter_in":0`, `"width_in":-1`, `"offset_mm":0.00001`, `"position":"Front"`,
		`"starting_distance":0`, `"tire_name":"A","starting_distance_unit":"mi"`,
	} {
		submitEquipment(t, h, member, version, 4, 422, `{"action":"create","set_name":"Road","items":[{"wheel_name":"A",`+details+`}]}`)
	}
	const bare = `{"action":"create","set_name":"Road","acquired_on":"2025-01-01","items":[{"wheel_name":"A","position":"front"}]}`
	submitEquipment(t, h, member, version, 4, 422, strings.Replace(bare, "2025-", "2999-", 1))
	submitEquipment(t, h, member, version, 4, 204, bare)
	wheels, version := equipmentState(t, h, member)
	submitEquipment(t, h, member, version, 5, 422, fmt.Sprintf(`{"action":"install","wheel_set_id":%q,"performed_on":"2026-01-01"}`, wheels[0].WheelSetID.String()))
}

func TestReplaceStoredTires(t *testing.T) {
	t.Parallel()
	h, db, member, _ := historyFixture(t)
	road := makeAssembly(t, h, member, 1, "Road", "")
	createdID(t, h, changesPath, member, workKey(4), wheelSwap(1, "", road.fitted("front")))
	id := createdID(t, h, wheelSetsPath, member, workKey(5), workVehicle+`"name":"Track"}`)
	a := makeAssembly(t, h, member, 6, "A", id)
	b := makeAssembly(t, h, member, 9, "B", id)
	_, version := equipmentState(t, h, member)
	replace := fmt.Sprintf(`{"action":"replace","performed_on":"2026-01-02","retire":true,"items":[
		{"wheel_id":%q,"tire_name":"New","starting_distance":0,"starting_distance_unit":"mi","starting_distance_source":"New tire"},
		{"wheel_id":%q,"tire_name":"New"}]}`, a.wheel, b.wheel)
	submitEquipment(t, h, member, version, 12, 422, strings.Replace(replace, b.wheel, road.wheel, 1))
	submitEquipment(t, h, member, version, 12, 422, strings.Replace(replace, `"retire":true`, `"reading":0,"unit":"mi"`, 1))
	submitEquipment(t, h, member, version, 12, 204, replace)
	submitEquipment(t, h, member, version, 12, 204, replace)
	wheels, _ := equipmentState(t, h, member)
	if len(wheels) != 3 || wheels[0].TireID.String() != road.tire || wheels[1].TireID.String() == a.tire || wheels[2].TireID.String() == b.tire {
		t.Fatal("wrong tires replaced")
	}
	checkMileage(t, h, member, wheels[1].TireID.String(), "0.0000", false, false)
	var ok bool
	err := db.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM wheel_changes)=1 AND (SELECT count(*) FROM wheel_installations)=1
		AND NOT EXISTS(SELECT FROM odometer_readings)
		AND (SELECT count(*) FROM tire_mountings WHERE dismounted_on='2026-01-02')=2
		AND (SELECT count(*) FROM tires WHERE retired_on='2026-01-02')=2
		AND (SELECT count(*) FROM tire_mountings WHERE mounted_on='2026-01-02' AND dismounted_on IS NULL)=2`).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("stored replacement changed installation history or lost pairings", err)
	}
}
