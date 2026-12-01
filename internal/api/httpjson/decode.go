package httpjson

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
)

// Decode reads the request body into dst, a pointer to the route's input
// type. The body must be application/json holding exactly one object with no
// key dst lacks. When it isn't, Decode answers the request, with
// unsupported_media_type, too_large, or invalid_request naming the problem,
// and returns false. The server caps the body's size before Decode reads it.
func (o Responder) Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		o.JSON(w, r, http.StatusUnsupportedMediaType, ErrorBody{Error: "unsupported_media_type"})
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if err == nil {
		// Anything after the object, even another object, is refused.
		var rest json.RawMessage
		if err = dec.Decode(&rest); errors.Is(err, io.EOF) {
			return true
		}
		if err == nil {
			o.Invalid(w, r, "body: must hold one JSON object")
			return false
		}
	}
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
// naming the field when it can but never repeating a value.
func describeJSONError(err error) string {
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "body: must be a JSON object"
	case errors.As(err, &typeErr) && typeErr.Field == "":
		return "body: must be a JSON object"
	case errors.As(err, &typeErr):
		return jsonPath(typeErr.Field) + ": must be " + describeType(typeErr.Type)
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return "body: unknown field " + strings.TrimPrefix(err.Error(), "json: unknown field ")
	default:
		return "body: malformed JSON"
	}
}

// jsonPath writes a decoder's field path, such as "lines.0.kind", the way a
// store's validation errors name fields: "lines[0].kind".
func jsonPath(field string) string {
	var b strings.Builder
	for i, part := range strings.Split(field, ".") {
		if _, err := strconv.Atoi(part); err == nil && i > 0 {
			b.WriteString("[" + part + "]")
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(part)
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
