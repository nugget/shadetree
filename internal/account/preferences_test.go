package account

import (
	"encoding/json/v2"
	"testing"
)

func TestPatchRoundTrip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		edit, effective string
	}{
		{`{}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}`},
		{`{"appearance":null,"vehicle_order":[]}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}`},
		{`{"vehicle_sort":null,"vehicle_order":null}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}`},
		{`{"distance_unit":null}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[]}`},
		{`{"distance_unit":"mi"}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[],"distance_unit":"mi"}`},
		{`{"distance_unit":"km"}`, `{"appearance":"system","vehicle_sort":"alphabetical","vehicle_order":[],"distance_unit":"km"}`},
		{`{"appearance":"light","vehicle_sort":"recent"}`, `{"appearance":"light","vehicle_sort":"recent","vehicle_order":[]}`},
		{`{"vehicle_sort":"custom","vehicle_order":["01947b6a-cb00-7000-8000-000000000003"]}`,
			`{"appearance":"system","vehicle_sort":"custom","vehicle_order":["01947b6a-cb00-7000-8000-000000000003"]}`},
	} {
		var p Patch
		if err := json.Unmarshal([]byte(tc.edit), &p); err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(p)
		if err != nil || string(wire) != tc.edit {
			t.Fatalf("patch %s became %s: %v", tc.edit, wire, err)
		}
		effective, err := json.Marshal(p.Effective())
		if err != nil || string(effective) != tc.effective {
			t.Fatalf("effective settings for %s: %s, %v", tc.edit, effective, err)
		}
	}
}

func TestInvalidPatch(t *testing.T) {
	t.Parallel()
	for _, edit := range []string{
		`{"appearance":""}`, `{"vehicle_sort":"manual"}`,
		`{"distance_unit":""}`, `{"distance_unit":"miles"}`,
		`{"vehicle_order":["01947b6a-cb00-7000-8000-000000000003","01947b6a-cb00-7000-8000-000000000003"]}`,
	} {
		var p Patch
		if err := json.Unmarshal([]byte(edit), &p); err != nil {
			t.Fatal(err)
		}
		if p.Validate() == nil {
			t.Errorf("accepted %s", edit)
		}
	}
}
