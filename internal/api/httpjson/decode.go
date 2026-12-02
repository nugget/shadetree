package httpjson

import (
	"encoding"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/nugget/shadetree/internal/check"
)

// Decode reads the request body into dst, a pointer to the route's input
// type. The body must be application/json holding exactly one object, whose
// keys match dst's exactly, case included, each at most once, in valid
// UTF-8. When it isn't, Decode answers the request, with
// unsupported_media_type, too_large, or invalid_request naming the problem,
// and returns false. The server caps the body's size before Decode reads it.
//
// A value type in dst may refuse its input by returning a *[check.Error]
// from UnmarshalJSON, with an empty Field; Decode names the field itself, as
// in "occurred_on: must be a date as YYYY-MM-DD".
func (o Responder) Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		o.JSON(w, r, http.StatusUnsupportedMediaType, ErrorBody{Error: "unsupported_media_type"})
		return false
	}
	// jsontext's defaults refuse repeated keys and invalid UTF-8 anywhere in
	// the body, details included.
	dec := jsontext.NewDecoder(r.Body)
	if dec.PeekKind() != '{' {
		if _, err := dec.ReadValue(); err != nil {
			return o.refuse(w, r, err)
		}
		o.Invalid(w, r, "body: must be a JSON object")
		return false
	}
	err = jsonv2.UnmarshalDecode(dec, dst, jsonv2.RejectUnknownMembers(true))
	if err == nil {
		// Anything after the object, even another object, is refused.
		if _, err = dec.ReadToken(); errors.Is(err, io.EOF) {
			return true
		}
		if err == nil {
			o.Invalid(w, r, "body: must hold one JSON object")
			return false
		}
	}
	return o.refuse(w, r, err)
}

// refuse answers a body that did not decode: too_large when the server's cap
// cut it off, and invalid_request otherwise.
func (o Responder) refuse(w http.ResponseWriter, r *http.Request, err error) bool {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		o.JSON(w, r, http.StatusRequestEntityTooLarge, ErrorBody{Error: "too_large"})
		return false
	}
	o.Invalid(w, r, describeJSONError(err))
	return false
}

// ParseID reads a record's ID from a path or query value. Only the plain
// decimal form of a positive int64 is accepted, with no sign or leading
// zeros, so each record has exactly one URL.
func ParseID(text string) (int64, bool) {
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != text {
		return 0, false
	}
	return id, true
}

// describeJSONError says what is wrong with a body that did not decode,
// naming the field when it can. It builds the text only from JSON pointers,
// Go types, and check.Error problems, never from err.Error(), because the
// decoder's own messages quote the client's values. A key repeated inside
// a free-form object, such as details, is reported as that object alone,
// since its keys are the client's data, not field names.
func describeJSONError(err error) string {
	var semantic *jsonv2.SemanticError
	var syntactic *jsontext.SyntacticError
	var problem *check.Error
	switch {
	case errors.Is(err, io.EOF):
		return "body: must be a JSON object"
	case errors.As(err, &syntactic) && errors.Is(err, jsontext.ErrDuplicateName):
		if name, ok := freeFormObject(syntactic.JSONPointer); ok {
			return name + ": holds a repeated key"
		}
		return fieldPath(syntactic.JSONPointer) + ": is repeated"
	case !errors.As(err, &semantic):
		return "body: malformed JSON"
	case errors.Is(err, jsonv2.ErrUnknownName):
		return fieldPath(semantic.JSONPointer.Parent()) + ": unknown field " + strconv.Quote(semantic.JSONPointer.LastToken())
	case errors.As(err, &problem):
		return fieldPath(semantic.JSONPointer) + ": " + problem.Problem
	case kindMismatch(semantic):
		return fieldPath(semantic.JSONPointer) + ": must be " + describeType(semantic.GoType)
	default:
		return fieldPath(semantic.JSONPointer) + ": is not valid"
	}
}

var (
	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// kindMismatch reports whether e is a JSON value of the wrong kind for a
// plain Go type, which describeType can name. A type with its own
// unmarshaling, such as time.Time, is left out: "must be a string" would be
// true but useless for a time.
func kindMismatch(e *jsonv2.SemanticError) bool {
	if e.GoType == nil {
		return false
	}
	if p := reflect.PointerTo(e.GoType); p.Implements(unmarshalerType) || p.Implements(textUnmarshalerType) {
		return false
	}
	return e.Err == nil || errors.Is(e.Err, strconv.ErrSyntax) || errors.Is(e.Err, strconv.ErrRange)
}

// freeForm names the objects whose keys are the client's data rather than
// field names: a record's details, and a reading's result. Every body that
// holds one holds it at the top level.
var freeForm = []string{"details", "result"}

// freeFormObject returns the free-form object that p points inside, if any.
// A pointer to the object itself is not inside it: the object's own key is
// a field name.
func freeFormObject(p jsontext.Pointer) (string, bool) {
	for _, name := range freeForm {
		if strings.HasPrefix(string(p), "/"+name+"/") {
			return name, true
		}
	}
	return "", false
}

// fieldPath writes a JSON pointer, such as /lines/0/kind, the way validation
// errors name fields: "lines[0].kind". The root is "body". It takes any
// integer token for an array index, which holds because only the free-form
// objects have keys of the client's choosing, and describeJSONError never
// passes it a pointer into one.
func fieldPath(p jsontext.Pointer) string {
	var b strings.Builder
	i := 0
	for token := range p.Tokens() {
		if _, err := strconv.Atoi(token); err == nil && i > 0 {
			b.WriteString("[" + token + "]")
		} else {
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(token)
		}
		i++
	}
	if b.Len() == 0 {
		return "body"
	}
	return b.String()
}

// describeType names a JSON type for an error message.
func describeType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "an integer"
	case reflect.String:
		return "a string"
	case reflect.Slice, reflect.Array:
		return "an array"
	case reflect.Struct, reflect.Map:
		return "an object"
	default:
		return "another type"
	}
}
