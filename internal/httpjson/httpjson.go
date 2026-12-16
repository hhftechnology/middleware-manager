// Package httpjson reads and writes the JSON bodies of this service's API.
//
// It holds the two halves every handler needs and nothing else: Write sends a
// value as the response, and Decode reads a request body into a value and
// refuses one that leaves a required field empty.
package httpjson

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
)

// ContentType is the media type every JSON response is sent with.
const ContentType = "application/json; charset=utf-8"

// requiredTag is the struct tag that marks a request field as required:
// `binding:"required"`. A field so marked must be present and not empty.
const requiredTag = "binding"

// Write sends v as the response body with the given status. A value that
// cannot be encoded is answered with a 500 and an empty object, because the
// status line has not been written yet and the caller must still get JSON.
func Write(w http.ResponseWriter, status int, v interface{}) {
	body, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte("{}")
	}
	w.Header().Set("Content-Type", ContentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Decode reads the request body as JSON into v and then checks every field
// tagged `binding:"required"`. A slice, map, pointer or interface field is
// missing when it is nil; any other field is missing when it holds its zero
// value. Nested structs are checked the same way; the elements of a slice are
// not. A request with no body at all fails with io.EOF, so a handler that
// treats an empty body as "use what is stored" can tell it from a bad one.
func Decode(r *http.Request, v interface{}) error {
	if r.Body == nil {
		return io.EOF
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return err
	}
	return checkRequired(reflect.ValueOf(v), "")
}

// checkRequired walks a struct, through any pointer, and reports the first
// required field that is missing.
func checkRequired(value reflect.Value, prefix string) error {
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil
	}
	typ := value.Type()
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		fieldValue := value.Field(i)
		name := prefix + jsonName(field)
		if isRequired(field) && isMissing(fieldValue) {
			return fmt.Errorf("the field %q is required", name)
		}
		if err := checkRequired(fieldValue, name+"."); err != nil {
			return err
		}
	}
	return nil
}

// isRequired reports whether a field carries the required tag.
func isRequired(field reflect.StructField) bool {
	for _, rule := range strings.Split(field.Tag.Get(requiredTag), ",") {
		if strings.TrimSpace(rule) == "required" {
			return true
		}
	}
	return false
}

// isMissing reports whether a required field was left empty.
func isMissing(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface:
		return value.IsNil()
	default:
		return value.IsZero()
	}
}

// jsonName is the name a field is sent under, for the error message.
func jsonName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	if name == "" || name == "-" {
		return field.Name
	}
	return name
}
