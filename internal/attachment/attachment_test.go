package attachment_test

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/nugget/shadetree/internal/attachment"
	"github.com/nugget/shadetree/internal/check"
	"github.com/nugget/shadetree/internal/document"
	"github.com/nugget/shadetree/internal/files"
)

func TestNormalize(t *testing.T) {
	t.Parallel()
	paperless := int64(18)
	f := attachment.Fields{OwnerType: attachment.OwnerRegistration, OwnerID: 3,
		FileSHA256: files.Digest(sha256.Sum256([]byte("synthetic title"))), Title: "\tTitle application ",
		Notes: "Page one\nPage two", PaperlessID: &paperless}
	if err := f.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	want := f
	want.Title = "Title application"
	if f != want {
		t.Fatalf("Normalize() = %+v, want %+v", f, want)
	}
	// A second run changes nothing, so the API and the store can both run
	// it.
	if err := f.Normalize(); err != nil || f != want {
		t.Fatalf("Normalize() again = %+v, %v; want %+v", f, err, want)
	}

	for _, test := range []struct {
		name  string
		f     attachment.Fields
		field string
	}{
		{"no owner type", attachment.Fields{OwnerID: 1, FileSHA256: want.FileSHA256}, "owner_type"},
		{"an owner type of no record", attachment.Fields{OwnerType: "job_types", OwnerID: 1,
			FileSHA256: want.FileSHA256}, "owner_type"},
		{"no owner", attachment.Fields{OwnerType: attachment.OwnerVehicle, FileSHA256: want.FileSHA256}, "owner_id"},
		{"no file", attachment.Fields{OwnerType: attachment.OwnerVehicle, OwnerID: 1}, "file_sha256"},
	} {
		var invalid *check.Error
		if err := test.f.Normalize(); !errors.As(err, &invalid) || invalid.Field != test.field {
			t.Errorf("Normalize() with %s error = %v, want a check.Error for %s", test.name, err, test.field)
		}
	}
}

func TestOwnerTypeCheck(t *testing.T) {
	t.Parallel()
	for _, ownerType := range attachment.OwnerTypes() {
		if err := ownerType.Check(); err != nil {
			t.Errorf("%q.Check() error = %v", ownerType, err)
		}
	}
	err := attachment.OwnerType("Vehicles").Check()
	if want := "owner_type: must be one of vehicles, work_records, registrations"; err == nil || err.Error() != want {
		t.Errorf("Check() of a miscased type error = %v, want %q", err, want)
	}
}

func TestFileCheck(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		file  attachment.File
		field string
	}{
		{attachment.File{ContentType: document.JPEG, ByteSize: 1}, ""},
		{attachment.File{ContentType: document.PDF, ByteSize: attachment.MaxBytes}, ""},
		{attachment.File{ContentType: "text/plain; charset=utf-8", ByteSize: 8}, "content_type"},
		{attachment.File{ContentType: document.PNG}, "byte_size"},
		{attachment.File{ContentType: document.PNG, ByteSize: attachment.MaxBytes + 1}, "byte_size"},
	} {
		err := test.file.Check()
		var invalid *check.Error
		if (test.field == "" && err != nil) || (test.field != "" && (!errors.As(err, &invalid) || invalid.Field != test.field)) {
			t.Errorf("Check() of %+v error = %v, want one for %q", test.file, err, test.field)
		}
	}
}
