package image

import (
	"encoding/json"
	"errors"
)

func parseImageFormatUpdate(raw json.RawMessage, field string) (*string, error) {
	expected := fixtureDiskFormat
	if field == "container_format" {
		expected = fixtureContainerFormat
	}
	var format *string
	if json.Unmarshal(raw, &format) != nil || (format != nil && *format != expected) {
		return nil, errors.New("the " + field + " value must be " + expected + " or null")
	}
	if format == nil {
		empty := ""
		format = &empty
	}
	return format, nil
}
