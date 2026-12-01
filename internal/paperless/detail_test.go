package paperless_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nugget/shadetree/internal/paperless"
)

func TestDetail(t *testing.T) {
	t.Parallel()
	const textCap, detailCap = 1000, 2000
	tagged, untagged, other := pdfDoc(7), pdfDoc(7), pdfDoc(7)
	untagged.tags = []int64{unconfiguredTag}
	other.tags = []int64{unconfiguredTag, 40}
	empty, atCap, overCap, huge := pdfDoc(7), pdfDoc(7), pdfDoc(7), pdfDoc(7)
	empty.text = ""
	atCap.text = strings.Repeat("é", textCap/2)
	overCap.text = strings.Repeat("x", textCap+1)
	huge.text = strings.Repeat("\n", detailCap)
	tests := []struct {
		name         string
		doc          doc
		tagged       bool
		text         string
		textTooLarge bool
		// requests is how many requests Detail sends: two when it reads
		// the document again without its text.
		requests int
	}{
		{name: "a tagged document", doc: tagged, tagged: true, text: tagged.text, requests: 1},
		{name: "a document tagged 40 and another tag", doc: other, tagged: true, text: other.text, requests: 1},
		{name: "a document no longer tagged", doc: untagged, text: untagged.text, requests: 1},
		{name: "a document without text", doc: empty, tagged: true, requests: 1},
		{name: "text at its cap", doc: atCap, tagged: true, text: atCap.text, requests: 1},
		{name: "text past its cap", doc: overCap, tagged: true, textTooLarge: true, requests: 1},
		{name: "a detail past its cap", doc: huge, tagged: true, textTooLarge: true, requests: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			c, s := serveFake(t, newFake(test.doc))
			limits := paperless.DefaultLimits()
			limits.TextBytes, limits.DetailBytes = textCap, detailCap
			paperless.SetLimits(c, limits)
			got, err := c.Detail(t.Context(), 7)
			if err != nil {
				t.Fatalf("Detail() error = %v", err)
			}
			want := paperless.Detail{
				ID: 7, Tagged: test.tagged, Checksum: test.doc.digest(), Text: test.text, TextTooLarge: test.textTooLarge,
			}
			if got != want {
				t.Errorf("Detail() = %+v, want %+v", got, want)
			}
			if requests := s.requests(); len(requests) != test.requests {
				t.Errorf("Detail() sent %d requests, want %d", len(requests), test.requests)
			} else if test.requests == 2 && requests[1].query != "fields=id,tags,versions" {
				t.Errorf("Detail() asked again with %q, want the fields without the text", requests[1].query)
			}
		})
	}
}

// detailAnswer returns a handler that answers every request with body,
// as JSON.
func detailAnswer(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
}

func TestDetailMakesTextValidUTF8(t *testing.T) {
	t.Parallel()
	const sum = "43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635"
	s := startServer(t, detailAnswer("{\"id\":7,\"tags\":[12],\"versions\":[{\"checksum\":\""+sum+"\"}],\"content\":\"a\xffb\\ud800c\"}"))
	got, err := s.client(t).Detail(t.Context(), 7)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if got.Text != "a�b�c" || !utf8.ValidString(got.Text) {
		t.Errorf("Detail().Text = %q, want invalid UTF-8 replaced with U+FFFD", got.Text)
	}
}

func TestDetailTakesTheNewestVersion(t *testing.T) {
	t.Parallel()
	const newest, older = "43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635", "00000000000000000000000000000000000000000000000000000000000000ff"
	s := startServer(t, detailAnswer(`{"id":7,"tags":[12],"versions":[{"checksum":"`+newest+`"},{"checksum":"`+older+`"}],"content":""}`))
	got, err := s.client(t).Detail(t.Context(), 7)
	if err != nil || got.Checksum.String() != newest {
		t.Errorf("Detail() = %+v, %v; want the newest version's checksum", got, err)
	}
}

func TestDetailRefusesBadAnswers(t *testing.T) {
	t.Parallel()
	const limit = 4096
	for _, f := range failures(limit) {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, f.answer)
			c := s.client(t)
			limits := paperless.DefaultLimits()
			limits.DetailBytes, limits.SlimDetailBytes = limit, limit
			limits.DetailTime = 10 * time.Second
			paperless.SetLimits(c, limits)
			_, err := c.Detail(t.Context(), 7)
			checkFailure(t, f, err)
		})
	}
}

func TestDetailRefusesAnswersThatBreakTheAPIsRules(t *testing.T) {
	t.Parallel()
	const sum = `"43d226fc8105f9b62e6fb8a4eb17a15c57ca63c3c25acf36fca3041c19a15635"`
	tests := []struct {
		name, body string
	}{
		{name: "another document", body: `{"id":8,"tags":[12],"versions":[{"checksum":` + sum + `}],"content":""}`},
		{name: "no ID", body: `{"tags":[12],"versions":[{"checksum":` + sum + `}],"content":""}`},
		{name: "no versions", body: `{"id":7,"tags":[12],"content":""}`},
		{name: "an empty list of versions", body: `{"id":7,"tags":[12],"versions":[],"content":""}`},
		{name: "a null checksum", body: `{"id":7,"tags":[12],"versions":[{"checksum":null}],"content":""}`},
		{name: "an upper-case checksum", body: `{"id":7,"tags":[12],"versions":[{"checksum":` + strings.ToUpper(sum) + `}],"content":""}`},
		{name: "a checksum that isn't a SHA-256", body: `{"id":7,"tags":[12],"versions":[{"checksum":"d41d8cd98f00b204e9800998ecf8427e"}],"content":""}`},
		{name: "no text field", body: `{"id":7,"tags":[12],"versions":[{"checksum":` + sum + `}]}`},
		{name: "a null text field", body: `{"id":7,"tags":[12],"versions":[{"checksum":` + sum + `}],"content":null}`},
		{name: "text that isn't a string", body: `{"id":7,"tags":[12],"versions":[{"checksum":` + sum + `}],"content":["` + sentinelText + `"]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := startServer(t, detailAnswer(test.body))
			_, err := s.client(t).Detail(t.Context(), 7)
			if !errors.Is(err, paperless.ErrBadResponse) {
				t.Errorf("Detail() error = %v, want ErrBadResponse", err)
			}
		})
	}
}

func TestDetailRefusesAnIDThatIsntPositive(t *testing.T) {
	t.Parallel()
	c, s := serveFake(t, newFake(pdfDoc(7)))
	for _, id := range []int64{0, -7} {
		if _, err := c.Detail(t.Context(), id); err == nil {
			t.Errorf("Detail(%d) error = nil, want one", id)
		}
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("Detail() sent %d requests, want none", len(got))
	}
}

func TestDetailStopsInTime(t *testing.T) {
	t.Parallel()
	s := startServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":7,"content":"`+sentinelText)
		flush(w)
		<-r.Context().Done()
	}))
	c := s.client(t)
	limits := paperless.DefaultLimits()
	limits.DetailTime = 50 * time.Millisecond
	paperless.SetLimits(c, limits)
	if _, err := c.Detail(t.Context(), 7); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Detail() error = %v, want the detail's time to run out", err)
	}
}
