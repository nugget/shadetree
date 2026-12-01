package paperless_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nugget/shadetree/internal/files"
	"github.com/nugget/shadetree/internal/paperless"
)

func TestList(t *testing.T) {
	t.Parallel()
	seven, nine, both := pdfDoc(7), pdfDoc(9), pdfDoc(12)
	nine.tags = []int64{40, unconfiguredTag}
	nine.mimeType = ""
	both.tags = []int64{12, 40}
	untagged := pdfDoc(15)
	untagged.tags = []int64{unconfiguredTag}
	bare := pdfDoc(16)
	bare.tags = nil
	tests := []struct {
		name    string
		fake    *fake
		version string
		want    []paperless.Document
		// refused is the ScopeError that List must return instead.
		refused *paperless.ScopeError
	}{
		{name: "the token sees the tagged documents alone", fake: newFake(nine, both, seven), want: []paperless.Document{
			{ID: 7, MimeType: "application/pdf", Checksum: seven.digest()},
			{ID: 9, Checksum: nine.digest()},
			{ID: 12, MimeType: "application/pdf", Checksum: both.digest()},
		}},
		{name: "documents became visible between the requests", fake: &fake{visible: 1, docs: []doc{seven, nine}}, want: []paperless.Document{
			{ID: 7, MimeType: "application/pdf", Checksum: seven.digest()},
			{ID: 9, Checksum: nine.digest()},
		}},
		{name: "no documents", fake: newFake(), want: []paperless.Document{}},
		{name: "a version unlike a version", fake: newFake(seven), version: "3.5.1 <script>", want: []paperless.Document{
			{ID: 7, MimeType: "application/pdf", Checksum: seven.digest()},
		}},
		{name: "a version too long to be one", fake: newFake(), version: strings.Repeat("1.", 20)},
		{name: "the token sees untagged documents", fake: &fake{visible: 3, docs: []doc{seven, nine}},
			refused: &paperless.ScopeError{Reason: paperless.ReasonOutsideScope, Visible: 3, InScope: 2}},
		{name: "the token sees untagged documents alone", fake: &fake{visible: 4},
			refused: &paperless.ScopeError{Reason: paperless.ReasonOutsideScope, Visible: 4}},
		{name: "a listed document without a configured tag", fake: newFake(seven, untagged),
			refused: &paperless.ScopeError{Reason: paperless.ReasonUntagged, Visible: 2, InScope: 2, ID: 15}},
		{name: "a listed document without tags", fake: newFake(bare, seven),
			refused: &paperless.ScopeError{Reason: paperless.ReasonUntagged, Visible: 2, InScope: 2, ID: 16}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler := http.Handler(test.fake)
			if test.version != "" {
				handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-Version", test.version)
					test.fake.ServeHTTP(w, r)
				})
			}
			s := startServer(t, handler)
			listing, err := s.client(t).List(t.Context())
			if test.refused != nil {
				scopeErr, ok := errors.AsType[*paperless.ScopeError](err)
				if !ok || *scopeErr != *test.refused {
					t.Fatalf("List() error = %#v, want %#v", err, test.refused)
				}
				return
			}
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			wantVersion := "3.5.1"
			if test.version != "" {
				wantVersion = ""
			}
			if listing.Visible != test.fake.visible || listing.Version != wantVersion || !slices.Equal(listing.Documents, test.want) {
				t.Errorf("List() = %+v, want %d visible, version %q, and %+v", listing, test.fake.visible, wantVersion, test.want)
			}
		})
	}
}

// listed returns a listed document as JSON, with tags and the newest
// version's checksum given as JSON.
func listed(id int64, tags, checksum string) string {
	return fmt.Sprintf(`{"id":%d,"title":%q,"tags":%s,"mime_type":"application/pdf","versions":[{"id":%d,"checksum":%s,"is_root":true}]}`,
		id, sentinelTitle, tags, id, checksum)
}

// listing returns a handler that answers the unfiltered listing with a
// count of visible, and the tagged listing with body.
func listing(visible int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		answer := body
		if !r.URL.Query().Has("tags__id__in") {
			answer = fmt.Sprintf(`{"count":%d,"next":null,"previous":null,"results":[{"id":1}]}`, visible)
		}
		_, _ = io.WriteString(w, answer)
	})
}

func TestListRefusesListingsThatDontAddUp(t *testing.T) {
	t.Parallel()
	const sum = `"43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635"`
	one, two := listed(1, "[12]", sum), listed(2, "[40]", sum)
	page := make([]string, 10001)
	for i := range page {
		page[i] = listed(int64(i+1), "[12]", sum)
	}
	tests := []struct {
		name, body string
		want       paperless.ScopeError
	}{
		{name: "a next page", body: `{"count":10001,"next":"https://example.com/api/documents/?page=2","previous":null,"results":[` + one + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonNextPage, Visible: 2, InScope: 10001}},
		{name: "one page larger than asked for", body: `{"count":10001,"next":null,"results":[` + strings.Join(page, ",") + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonNextPage, Visible: 2, InScope: 10001}},
		{name: "a count above the results", body: `{"count":3,"next":null,"results":[` + one + `,` + two + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonCountMismatch, Visible: 2, InScope: 3}},
		{name: "a count below the results", body: `{"count":1,"next":null,"results":[` + one + `,` + two + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonCountMismatch, Visible: 2, InScope: 1}},
		{name: "ID 0", body: `{"count":2,"next":null,"results":[` + one + `,` + listed(0, "[12]", sum) + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonBadID, Visible: 2, InScope: 2}},
		{name: "a negative ID", body: `{"count":1,"next":null,"results":[` + listed(-4, "[12]", sum) + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonBadID, Visible: 2, InScope: 1}},
		{name: "no ID", body: `{"count":1,"next":null,"results":[{"tags":[12],"versions":[]}]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonBadID, Visible: 2, InScope: 1}},
		{name: "a repeated ID", body: `{"count":2,"next":null,"results":[` + two + `,` + listed(2, "[12]", sum) + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonRepeatedID, Visible: 2, InScope: 2, ID: 2}},
		{name: "a whole archive for a filter it ignored", body: `{"count":2,"next":null,"results":[` + one + `,` + listed(3, "[9001,9002]", sum) + `]}`,
			want: paperless.ScopeError{Reason: paperless.ReasonUntagged, Visible: 2, InScope: 2, ID: 3}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, listing(2, test.body))
			_, err := s.client(t).List(t.Context())
			scopeErr, ok := errors.AsType[*paperless.ScopeError](err)
			if !ok || *scopeErr != test.want {
				t.Fatalf("List() error = %#v, want %#v", err, test.want)
			}
			if strings.Contains(err.Error(), sentinelTitle) {
				t.Errorf("List() error = %q repeats a title", err)
			}
			if len(s.requests()) != 2 {
				t.Errorf("List() sent %d requests, want the two listings alone", len(s.requests()))
			}
		})
	}
}

func TestListLeavesBadChecksumsZero(t *testing.T) {
	t.Parallel()
	const good = "43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635"
	checksums := []string{
		strconv.Quote(strings.ToUpper(good)), strconv.Quote(good[:63]), strconv.Quote(good + "0"),
		strconv.Quote(good[:62] + "zz"), strconv.Quote(strings.Repeat("0", 64)), `""`, `null`,
	}
	results := []string{listed(1, "[12]", strconv.Quote(good))}
	for i, checksum := range checksums {
		results = append(results, listed(int64(i+2), "[12]", checksum))
	}
	results = append(results,
		`{"id":20,"tags":[12],"versions":[]}`,
		`{"id":21,"tags":[12]}`,
		// The newest version comes first, and it alone counts.
		`{"id":22,"tags":[12],"versions":[{"checksum":"`+strings.ToUpper(good)+`"},{"checksum":"`+good+`"}]}`,
		`{"id":23,"tags":[12],"versions":[{"checksum":"`+good+`"},{"checksum":"`+strings.ToUpper(good)+`"}]}`,
	)
	body := fmt.Sprintf(`{"count":%d,"next":null,"results":[%s]}`, len(results), strings.Join(results, ","))
	s := startServer(t, listing(len(results), body))
	got, err := s.client(t).List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	want, err := files.ParseDigest(good)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range got.Documents {
		valid := d.ID == 1 || d.ID == 23
		if (valid && d.Checksum != want) || (!valid && !d.Checksum.IsZero()) {
			t.Errorf("document %d's checksum = %s, want %s", d.ID, d.Checksum, map[bool]string{true: good, false: "the zero digest"}[valid])
		}
	}
	if len(got.Documents) != len(results) {
		t.Errorf("List() listed %d documents, want %d", len(got.Documents), len(results))
	}
}

func TestListRefusesBadAnswers(t *testing.T) {
	t.Parallel()
	const limit = 4096
	for _, target := range []string{"count", "list"} {
		for _, f := range failures(limit) {
			t.Run(target+": "+f.name, func(t *testing.T) {
				t.Parallel()
				fake := newFake(pdfDoc(7))
				s := startServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Has("tags__id__in") == (target == "list") {
						f.answer(w, r)
						return
					}
					fake.ServeHTTP(w, r)
				}))
				c := s.client(t)
				limits := paperless.DefaultLimits()
				limits.ListBytes = limit
				limits.ListTime = 10 * time.Second
				paperless.SetLimits(c, limits)
				_, err := c.List(t.Context())
				checkFailure(t, f, err)
			})
		}
	}
}

func TestListRefusesAnswersWithoutTheirParts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, count, list string
	}{
		{name: "a count without a count", count: `{"next":null,"results":[]}`},
		{name: "a negative count", count: `{"count":-1}`},
		{name: "a null count", count: `{"count":null}`},
		{name: "a listing without a count", list: `{"next":null,"results":[]}`},
		{name: "a listing without results", list: `{"count":0,"next":null}`},
		{name: "a listing whose results are null", list: `{"count":0,"next":null,"results":null}`},
		{name: "a listing that is an array", list: `[]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				body := cmp.Or(test.list, `{"count":0,"next":null,"results":[]}`)
				if !r.URL.Query().Has("tags__id__in") {
					body = cmp.Or(test.count, `{"count":0}`)
				}
				_, _ = io.WriteString(w, body)
			}))
			if _, err := s.client(t).List(t.Context()); !errors.Is(err, paperless.ErrBadResponse) {
				t.Errorf("List() error = %v, want ErrBadResponse", err)
			}
		})
	}
}

func TestListStopsInTime(t *testing.T) {
	t.Parallel()
	stall := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"count":`)
		flush(w)
		<-r.Context().Done()
	})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "past the listing's time", ctx: t.Context(), want: context.DeadlineExceeded},
		{name: "a canceled context", ctx: canceled, want: context.Canceled},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, stall)
			c := s.client(t)
			limits := paperless.DefaultLimits()
			limits.ListTime = 50 * time.Millisecond
			paperless.SetLimits(c, limits)
			if _, err := c.List(test.ctx); !errors.Is(err, test.want) {
				t.Errorf("List() error = %v, want %v", err, test.want)
			}
		})
	}
}
