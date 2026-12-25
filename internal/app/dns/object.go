package dns

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Object is a decoded JSON object. It keeps the order of its members because
// Designate reports the first one that fails. Member values are nil, bool,
// string, json.Number, []any, or *Object.
type Object struct {
	names  []string
	values map[string]any
}

func (o *Object) Set(name string, value any) {
	if _, ok := o.values[name]; !ok {
		o.names = append(o.names, name)
	}
	if o.values == nil {
		o.values = make(map[string]any)
	}
	o.values[name] = value
}

// Get finds a member. It reports false for one that is absent.
func (o *Object) Get(name string) (any, bool) {
	value, ok := o.values[name]
	return value, ok
}

func (o *Object) take(name string) (any, bool) {
	value, ok := o.values[name]
	if ok {
		delete(o.values, name)
		o.names = slices.DeleteFunc(o.names, func(other string) bool { return other == name })
	}
	return value, ok
}

// typeError is a failure that Designate reports with the name of the Python
// exception behind it.
type typeError struct {
	name    string
	message string
}

func (e *typeError) Error() string { return e.message }

func valueError(format string, args ...any) error {
	return &typeError{name: "ValueError", message: fmt.Sprintf(format, args...)}
}

// unreadable renders a parsing failure as DesignateAdapter.parse does.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/base.py
func unreadable(err error) error {
	failure, ok := err.(*typeError)
	if !ok {
		return err
	}
	article := "a " + failure.name + " error"
	switch failure.name {
	case "TypeError":
		article = "a TypeError"
	case "AttributeError":
		article = "an AttributeError"
	}
	return &Error{
		Kind:    KindInvalidObject,
		Message: "Provided object is not valid. Got " + article + " with message " + failure.message,
	}
}

// member describes how the API may write one property of a resource.
type member struct {
	// immutable members can be set until they have a value.
	immutable bool
	// writable is false for members that only echo their current value.
	writable bool
	current  any
	set      func(any) error
}

// parseMembers applies a request body to a resource in member order.
func parseMembers(body *Object, members map[string]member, resource string) error {
	var refused []string
	for _, name := range body.names {
		value := body.values[name]
		property, known := members[name]
		if !known {
			refused = append(refused, pythontext.Repr(name))
			continue
		}
		changes := !equalValues(property.current, value)
		if property.immutable && !isEmpty(property.current) && changes ||
			!property.immutable && !property.writable && changes {
			refused = append(refused, pythontext.Repr(name))
			break
		}
		if property.set == nil {
			continue
		}
		if err := property.set(value); err != nil {
			return unreadable(err)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return &Error{Kind: KindInvalidObject, Message: fmt.Sprintf(
		"Provided object does not match schema. Keys [%s] are not valid for %s",
		strings.Join(refused, ", "), resource)}
}

func requireObject(body any) (*Object, error) {
	object, ok := body.(*Object)
	if !ok {
		return nil, unreadable(&typeError{
			name:    "AttributeError",
			message: fmt.Sprintf("'%s' object has no attribute 'items'", typeName(body)),
		})
	}
	return object, nil
}

func isEmpty(value any) bool {
	value = dereference(value)
	return value == nil || value == ""
}

func equalValues(current, value any) bool {
	current = dereference(current)
	switch value := value.(type) {
	case nil, string:
		return current == value
	case bool, json.Number:
		held, isNumber := numeric(current)
		given, ok := numeric(value)
		return isNumber && ok && held == given
	default:
		return false
	}
}

func numeric(value any) (float64, bool) {
	switch value := value.(type) {
	case bool:
		if value {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(value), true
	case json.Number:
		number, err := value.Float64()
		return number, err == nil
	default:
		return 0, false
	}
}

func stamp(at any) any {
	if moment, ok := at.(time.Time); ok && moment.IsZero() {
		return nil
	}
	return dereference(at)
}

func dereference(value any) any {
	if pointer := reflect.ValueOf(value); pointer.Kind() == reflect.Pointer {
		if pointer.IsNil() {
			return nil
		}
		return pointer.Elem().Interface()
	}
	return value
}

func typeName(value any) string {
	switch value := value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case json.Number:
		if strings.ContainsAny(value.String(), ".eE") {
			return "float"
		}
		return "int"
	case []any:
		return "list"
	default:
		return "dict"
	}
}

// pythonString is Python's str() of a decoded value.
func pythonString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return pythonRepr(value)
}

// Text renders a value of a request body as Python does.
func Text(value any) string { return pythonString(value) }

func pythonRepr(value any) string {
	switch value := value.(type) {
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(value)
	case json.Number:
		return pythontext.NumberRepr(value)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = pythonRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *Object:
		items := make([]string, len(value.names))
		for i, name := range value.names {
			items[i] = pythontext.Repr(name) + ": " + pythonRepr(value.values[name])
		}
		return "{" + strings.Join(items, ", ") + "}"
	default:
		return "None"
	}
}

// readText coerces a value as Designate's StringFields do.
func readText(field string, value any, maximum int) (*string, error) {
	switch value.(type) {
	case nil:
		return nil, nil
	case []any, *Object:
		return nil, valueError("A string is required in field %s, not a %s", field, typeName(value))
	}
	text := pythonString(value)
	if maximum > 0 && len([]rune(text)) > maximum {
		return nil, valueError("Value too long for %s", field)
	}
	return &text, nil
}

// requireText refuses null for a property that needs a value.
func requireText(field string, value any, maximum int) (string, error) {
	text, err := readText(field, value, maximum)
	if err != nil {
		return "", err
	}
	if text == nil {
		return "", valueError("Field `%s' cannot be None", field)
	}
	return *text, nil
}

// readInteger coerces a value as Designate's IntegerFields do.
func readInteger(field string, value any, minimum, maximum int64) (*int64, error) {
	if value == nil {
		return nil, nil
	}
	number, err := pythonInt(value)
	if err != nil {
		return nil, err
	}
	if number < minimum {
		return nil, valueError("Value must be >= %d for field %s", minimum, field)
	}
	if number > maximum {
		return nil, valueError("Value too high for %s", field)
	}
	return &number, nil
}

// pythonInt is Python's int(), saturated to 64 bits.
func pythonInt(value any) (int64, error) {
	var digits string
	switch value := value.(type) {
	case bool:
		if value {
			return 1, nil
		}
		return 0, nil
	case json.Number:
		if typeName(value) == "float" {
			number, _, err := big.ParseFloat(value.String(), 10, 64, big.ToZero)
			if err != nil {
				return 0, valueError("cannot convert %s to integer", value)
			}
			integer, _ := number.Int64()
			return integer, nil
		}
		digits = value.String()
	case string:
		parsed, ok := integers.Parse(value)
		if !ok {
			return 0, valueError("%s", pythontext.InvalidIntLiteral(value))
		}
		digits = parsed
	default:
		return 0, &typeError{name: "TypeError", message: "int() argument must be a string, " +
			"a bytes-like object or a real number, not '" + typeName(value) + "'"}
	}
	integer, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		if strings.HasPrefix(digits, "-") {
			return math.MinInt64, nil
		}
		return math.MaxInt64, nil
	}
	return integer, nil
}
