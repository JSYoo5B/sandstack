package server_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var standardTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`)

func withoutTimestamps(t *testing.T, body string) string {
	t.Helper()
	var decoded any
	require.NoError(t, json.Unmarshal([]byte(body), &decoded))
	var strip func(any)
	strip = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			for _, key := range []string{"created_at", "updated_at"} {
				if stamp, ok := typed[key]; ok {
					text, isText := stamp.(string)
					require.True(t, isText && standardTimestamp.MatchString(text), "%s: %v", key, stamp)
					delete(typed, key)
				}
			}
			for _, nested := range typed {
				strip(nested)
			}
		case []any:
			for _, nested := range typed {
				strip(nested)
			}
		}
	}
	strip(decoded)
	encoded, err := json.Marshal(decoded)
	require.NoError(t, err)
	return string(encoded)
}

func withoutRevisionState[T any](value T) T {
	return scrubRevisionState(reflect.ValueOf(&value).Elem()).Interface().(T)
}

func scrubRevisionState(value reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return value
		}
		copied := reflect.New(value.Type().Elem())
		copied.Elem().Set(scrubRevisionState(value.Elem()))
		return copied
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			return value
		}
		copied := reflect.New(value.Type()).Elem()
		copied.Set(value)
		for i := range value.NumField() {
			field := value.Type().Field(i)
			if !field.IsExported() {
				continue
			}
			if field.Name == "RevisionNumber" || field.Name == "UpdatedAt" {
				copied.Field(i).SetZero()
				continue
			}
			copied.Field(i).Set(scrubRevisionState(value.Field(i)))
		}
		return copied
	case reflect.Slice:
		if value.IsNil() {
			return value
		}
		copied := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := range value.Len() {
			copied.Index(i).Set(scrubRevisionState(value.Index(i)))
		}
		return copied
	case reflect.Map:
		if value.IsNil() {
			return value
		}
		copied := reflect.MakeMapWithSize(value.Type(), value.Len())
		for _, key := range value.MapKeys() {
			if key.Kind() == reflect.String && (key.String() == "revision_number" || key.String() == "updated_at") {
				continue
			}
			copied.SetMapIndex(key, scrubRevisionState(value.MapIndex(key)))
		}
		return copied
	case reflect.Interface:
		if value.IsNil() {
			return value
		}
		copied := reflect.New(value.Type()).Elem()
		copied.Set(scrubRevisionState(value.Elem()))
		return copied
	}
	return value
}

func withoutRevisionJSON(t *testing.T, body string) string {
	t.Helper()
	var decoded any
	require.NoError(t, json.Unmarshal([]byte(body), &decoded))
	encoded, err := json.Marshal(withoutRevisionState(decoded))
	require.NoError(t, err)
	return string(encoded)
}
