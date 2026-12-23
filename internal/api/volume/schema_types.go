package volume

import (
	"regexp"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	nameSchema = schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength),
		formatIs("name", checkNameFormat))
	optionalTextSchema = schemaOf(typeIs("string", "null"), minLength(0), maxLength(maxVolumeTextLength))
	descriptionSchema  = append(schemaOf(typeIs("string", "null"), minLength(0), maxLength(maxVolumeTextLength)), printableText)
	booleanSchema      = schemaOf(typeIs("boolean", "string"), enumOf(cinderBooleanEnum, isCinderBoolean))
	uuidSchema         = schemaOf(typeIs("string"), formatIs("uuid", checkUUIDFormat))

	metadataKeyPattern = schemaPattern{
		text:    "^[a-zA-Z0-9-_:. /]{1,255}$",
		pattern: regexp.MustCompile(`^[a-zA-Z0-9_:. /-]{1,255}\n?$`),
		schema:  schemaOf(typeIs("string"), maxLength(maxVolumeTextLength)),
	}
	metadataAllowsNullSchema = schemaOf(typeIs("object", "null"), patternProperties(metadataKeyPattern),
		noAdditionalProperties(nil, metadataKeyPattern))
)

func envelopeSchema(key string, body jsonSchema) jsonSchema {
	return schemaOf(
		typeIs("object"),
		properties(property("type", nil), property(key, body)),
		required(key),
		noAdditionalProperties([]string{"type", key}),
	)
}

func actionSchema(key string, body jsonSchema) jsonSchema {
	return schemaOf(
		typeIs("object"),
		properties(property(key, body)),
		required(key),
		noAdditionalProperties([]string{key}),
	)
}

func isCinderBoolean(value *jsonValue) bool {
	_, ok := parseCinderBoolean(value.raw)
	return ok
}

func checkUUIDFormat(node schemaNode) (bool, *schemaFault) {
	return node.value.kind != kindString || isUUIDLike(node.value.text), nil
}

func checkNameFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	switch {
	case node.value.text == "":
		return false, directFault("An invalid 'name' value was provided. The 'name' can not be None.")
	case pythontext.TrimSpace(node.value.text) == "":
		return false, directFault("An invalid 'name' value was provided. The 'name' can not be empty.")
	}
	return true, nil
}
