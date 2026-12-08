// Package ec2sign verifies Keystone EC2 exchange signatures against the
// python-keystoneclient 6.0.0 Ec2Signer contract. It does not authorize users,
// validate timestamps, or implement the separate S3 signed-token protocol.
package ec2sign

// Field is one entry of a decoded JSON object. Object order matters for native
// signature version 1 and for headers whose names differ only by case.
type Field struct {
	Name  string
	Value any
}

// Object preserves JSON object insertion order. Nested objects use Object,
// arrays use []any, and numbers use json.Number. Duplicate names have the last
// value at the first name's position, matching Python's JSON dictionaries.
type Object []Field

// TypeError identifies a Python TypeError in the pinned signing path. Its
// caller maps the category according to the API's native error handling.
type TypeError struct{ Message string }

func (e *TypeError) Error() string { return e.Message }

// UnexpectedError identifies other native signing exceptions, including
// missing keys and invalid algorithm formats. It has no transport semantics.
type UnexpectedError struct{ Message string }

func (e *UnexpectedError) Error() string { return e.Message }

func (object Object) get(name string) (any, bool) {
	for i := len(object) - 1; i >= 0; i-- {
		if object[i].Name == name {
			return object[i].Value, true
		}
	}
	return nil, false
}

func normalized(object Object) Object {
	result := make(Object, 0, len(object))
	positions := map[string]int{}
	for _, field := range object {
		if index, found := positions[field.Name]; found {
			result[index].Value = field.Value
		} else {
			positions[field.Name] = len(result)
			result = append(result, field)
		}
	}
	return result
}

func required(object Object, name string) (any, error) {
	if value, found := object.get(name); found {
		return value, nil
	}
	return nil, &UnexpectedError{Message: "'" + name + "'"}
}
