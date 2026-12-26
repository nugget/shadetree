package dbtest

import "testing"

func TestTemplateIsolation(t *testing.T) {
	t.Parallel()
	var source Template
	t.Cleanup(func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	})
	first := source.Clone(t)
	owner := OpenPool(t, first.OwnerURL)
	if _, err := owner.Exec(t.Context(), "INSERT INTO users(username) VALUES ('only-first')"); err != nil {
		t.Fatal(err)
	}
	second := source.Clone(t)
	for _, tc := range []struct {
		archive Archive
		want    bool
	}{{first, true}, {second, false}} {
		app := OpenPool(t, tc.archive.AppURL)
		var found, canSet bool
		err := app.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM users WHERE username='only-first'),
			pg_has_role(current_user,$1::name,'SET')`, tc.archive.Owner).Scan(&found, &canSet)
		if err != nil {
			t.Fatal(err)
		}
		if found != tc.want || canSet {
			t.Errorf("fixture visible = %t, want %t, can assume owner = %t", found, tc.want, canSet)
		}
	}
}
