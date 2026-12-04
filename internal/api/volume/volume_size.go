package volume

import (
	"errors"
	"math"
	"math/big"
	"regexp"
	"strings"
)

var (
	volumeSizeSchema = schemaOf(
		typeIs("integer", "string"),
		matchesPattern("^[0-9]+$", regexp.MustCompile(`^[0-9]+\n?$`)),
		numberAtLeast(1),
		numberAtMost(math.MaxInt32),
	)
	nullableVolumeSizeSchema = schemaOf(
		typeIs("integer", "string", "null"),
		matchesPattern("^[0-9]+$", regexp.MustCompile(`^[0-9]+\n?$`)),
		numberAtLeast(1),
		numberAtMost(math.MaxInt32),
	)
	extendSchema = closedObject([]schemaProperty{property("new_size", volumeSizeSchema)}, required("new_size"))
)

func cinderInteger(value *jsonValue) (*big.Int, bool) {
	text := string(value.raw)
	if value.kind == kindString {
		text = strings.TrimSpace(value.text)
	} else if value.kind != kindNumber {
		return nil, false
	}
	return new(big.Int).SetString(text, 10)
}

func numberAtLeast(limit int64) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		number, ok := cinderInteger(node.value)
		if !ok || number.Cmp(big.NewInt(limit)) >= 0 {
			return nil
		}
		return node.fault(number.String() + " is less than the minimum of " + big.NewInt(limit).String())
	}
}

func numberAtMost(limit int64) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		number, ok := cinderInteger(node.value)
		if !ok || number.Cmp(big.NewInt(limit)) <= 0 {
			return nil
		}
		return node.fault(number.String() + " is greater than the maximum of " + big.NewInt(limit).String())
	}
}

func parseVolumeSize(field string, raw []byte, schema jsonSchema) (*int, error) {
	value, ok := decodeJSONValue(raw)
	if !ok {
		return nil, errInvalidVolumeObject
	}
	if fault := schema.check(schemaNode{}.child(field, value)); fault != nil {
		return nil, errors.New(fault.String())
	}
	if value.kind == kindNull {
		return nil, nil
	}
	number, _ := cinderInteger(value)
	size := int(number.Int64())
	return &size, nil
}
