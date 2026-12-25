package api

import (
	"encoding/json/v2"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nugget/shadetree/internal/database/dbtest"
	"github.com/nugget/shadetree/internal/fuel"
	"github.com/nugget/shadetree/internal/store"
)

// Submit the explorer's examples to the real handlers, carrying the receipt
// and profile version across requests just as an operator would.
func TestOpenAPIExamples(t *testing.T) {
	t.Parallel()
	db := dbtest.NewPool(t)
	if _, err := db.Exec(t.Context(), "INSERT INTO users(username) VALUES ('editor')"); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.IssueToken(t.Context(), db, "editor", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, slog.New(slog.DiscardHandler))
	doc := readReference(t)
	create := doc.Paths["/vehicles"]["post"]
	key := create.example("header", "Idempotency-Key")
	body := create.RequestBody.Content["application/json"].Example.String()
	receipt := request(t, h, 201, "POST", fleetPath, token, key, body)
	path := receipt.Header().Get("Location")
	profile := request(t, h, 200, "GET", path, token, "", "")
	tag := profile.Header().Get("ETag")
	vehicleID := strings.TrimPrefix(path, fleetPath+"/")
	file := sendFile(t, h, 201, token, testKey, "file", thumbnailPNG(t))
	link := createdID(t, h, attachmentPath, token, nextKey, `{"media_id":"`+file+`","vehicle_id":"`+vehicleID+`"}`)
	edit := doc.Paths["/vehicles/{id}"]["put"].RequestBody.Content["application/json"].Example.String()
	exampleLink := fields(t, []byte(edit))["thumbnail_attachment_id"]
	if len(exampleLink) == 0 {
		t.Fatal("expected a thumbnail selection in the replacement example")
	}
	edit = strings.Replace(edit, string(exampleLink), strconv.Quote(link), 1)
	request(t, h, 204, "PUT", path, token, tag, edit)
	request(t, h, 412, "PUT", path, token, tag, edit)
	if _, err := db.Exec(t.Context(), "INSERT INTO vehicles(id,display_name) VALUES ($1,'Destination')", otherID); err != nil {
		t.Fatal(err)
	}
	exampleID := doc.Paths["/vehicles/{id}"]["get"].example("path", "id")
	for _, collection := range []string{"/odometer-readings", "/fuel-fills", "/registrations", "/events", "/logbook-entries"} {
		post := doc.Paths[collection]["post"]
		put := doc.Paths[collection+"/{id}"]["put"]
		input := func(op operation) string {
			return strings.ReplaceAll(op.RequestBody.Content["application/json"].Example.String(), exampleID, vehicleID)
		}
		receipt := request(t, h, 201, "POST", "/api/v1"+collection, token, post.example("header", "Idempotency-Key"), input(post))
		resource := receipt.Header().Get("Location")
		current := request(t, h, 200, "GET", resource, token, "", "")
		edit := input(put)
		if collection == "/events" {
			request(t, h, 204, "PUT", resource, token, current.Header().Get("ETag"), edit)
			request(t, h, 412, "PUT", resource, token, current.Header().Get("ETag"), edit)
			request(t, h, 200, "GET", path+collection, token, "", "")
			request(t, h, 200, "GET", eventsPath, token, "", "")
			request(t, h, 200, "GET", resource+"/odometer-readings", token, "", "")
			continue
		}
		patch := input(doc.Paths[collection+"/{id}"]["patch"])
		var move fuel.Reassignment
		if err := json.Unmarshal([]byte(patch), &move); err != nil || !move.VehicleID.Valid {
			t.Fatal("expected a destination in the correction example")
		}
		patch = strings.Replace(patch, move.VehicleID.String(), otherID, 1)
		if collection == "/fuel-fills" {
			var f fuel.Fill
			if err := json.Unmarshal(current.Body.Bytes(), &f); err != nil || f.OdometerReadingID == nil {
				t.Fatal("fill example did not create an observation")
			}
			sample := doc.Paths[collection+"/{id}"]["get"].Responses["200"].Content["application/json"].Example
			var example fuel.Fill
			if err := json.Unmarshal(sample, &example); err != nil || example.OdometerReadingID == nil {
				t.Fatal("expected a linked reading in the fill example")
			}
			edit = strings.ReplaceAll(edit, example.OdometerReadingID.String(), f.OdometerReadingID.String())
			if move.OdometerReadingETag == nil || !strings.HasPrefix(*move.OdometerReadingETag, `"`) || !strings.HasSuffix(*move.OdometerReadingETag, `"`) {
				t.Fatal("expected a quoted reading ETag")
			}
			reading := request(t, h, 200, "GET", readingPath+"/"+f.OdometerReadingID.String(), token, "", "")
			patch = strings.Replace(patch, strconv.Quote(*move.OdometerReadingETag), strconv.Quote(reading.Header().Get("ETag")), 1)
		}
		version := current.Header().Get("ETag")
		request(t, h, 204, "PUT", resource, token, version, edit)
		request(t, h, 412, "PUT", resource, token, version, edit)
		request(t, h, 200, "GET", path+collection, token, "", "")
		current = request(t, h, 200, "GET", resource, token, "", "")
		request(t, h, 204, "PATCH", resource, token, current.Header().Get("ETag"), patch)
	}
}

func TestMediaExamples(t *testing.T) {
	t.Parallel()
	h, _, token, _ := historyFixture(t)
	paths := readReference(t).Paths
	upload := paths["/media"]["post"]
	var fields map[string]string
	if err := json.Unmarshal(upload.RequestBody.Content["multipart/form-data"].Example, &fields); err != nil {
		t.Fatal(err)
	}
	var form []string
	for k, v := range fields {
		form = append(form, k, v)
	}
	id := sendFile(t, h, 201, token, upload.example("header", "Idempotency-Key"), form...)
	path := mediaPath + "/" + id
	read := request(t, h, 200, "GET", path, token, "", "")
	example := paths["/media/{id}"]["get"].Responses["200"].Content["application/json"].Example
	var want, got store.Original
	if json.Unmarshal(example, &want) != nil || json.Unmarshal(read.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("upload metadata or digest differs from the example")
	}
	if request(t, h, 200, "GET", path+"/content", token, "", "").Body.String() != fields["file"] {
		t.Fatal("file differs from example")
	}
	edit := paths["/media/{id}"]["put"].RequestBody.Content["application/json"].Example.String()
	request(t, h, 204, "PUT", path, token, read.Header().Get("ETag"), edit)
	fill := createdID(t, h, fillPath, token, testKey, minimalFill+"}")
	ids := strings.NewReplacer(paths["/media/{id}"]["get"].example("path", "id"), id, paths["/fuel-fills/{id}"]["get"].example("path", "id"), fill)
	attach := paths["/media-attachments"]["post"]
	body := ids.Replace(attach.RequestBody.Content["application/json"].Example.String())
	link := createdID(t, h, attachmentPath, token, attach.example("header", "Idempotency-Key"), body)
	path = attachmentPath + "/" + link
	read = request(t, h, 200, "GET", path, token, "", "")
	edit = ids.Replace(paths["/media-attachments/{id}"]["put"].RequestBody.Content["application/json"].Example.String())
	request(t, h, 204, "PUT", path, token, read.Header().Get("ETag"), edit)
	request(t, h, 200, "GET", attachmentList, token, "", "")
}

func (op operation) example(in, name string) string {
	for _, p := range op.Parameters {
		if p.In == in && p.Name == name {
			value, _ := p.Example.(string)
			return value
		}
	}
	return ""
}

func TestOpenAPIMediaReader(t *testing.T) {
	t.Parallel()
	paths := readReference(t).Paths
	op := paths["/media/{id}/preview"]["get"]
	defaults := make(map[string]any)
	for _, param := range op.Parameters {
		if param.In == "query" {
			defaults[param.Name] = param.Schema.Default
			if param.Name == "size" && !reflect.DeepEqual(param.Schema.Enum, []any{float64(2048), float64(4096)}) {
				t.Error("unexpected preview sizes")
			}
		}
	}
	if defaults["page"] != float64(1) || defaults["size"] != float64(2048) {
		t.Error("missing default preview parameters")
	}
	for path, names := range map[string][]string{
		"/media/{id}":         {"X-Shadetree-Original-Format", "X-Shadetree-Vehicle-ID"},
		"/media/{id}/preview": {"X-Shadetree-Preview-Page", "X-Shadetree-Preview-Pages"},
	} {
		for _, name := range names {
			header := paths[path]["get"].Responses["200"].Headers[name]
			if header.Required || header.Example == "" {
				t.Errorf("expected optional %s header with example", name)
			}
		}
	}
}
