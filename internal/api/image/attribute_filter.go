package image

import (
	"math/big"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

var imageNumericAttributes = map[string]app.NumericAttribute{
	"size": app.AttributeSize, "virtual_size": app.AttributeVirtualSize,
	"min_disk": app.AttributeMinDisk, "min_ram": app.AttributeMinRAM,
}

// addImageAttributeFilter handles parameters that have no dedicated filter:
// image columns compare as columns and every other name selects a property.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L467-L585
func addImageAttributeFilter(filter *app.ListFilter, field, value string) error {
	name, lower := strings.CutSuffix(field, "_min")
	upper := false
	if !lower {
		name, upper = strings.CutSuffix(field, "_max")
	}
	switch {
	case lower || upper:
		bound, err := parseImageSizeFilter(value)
		if err != nil {
			return err
		}
		attribute, ok := imageNumericAttributes[name]
		if !ok {
			return errImageListParameter
		}
		numeric := app.NumericFilter{Attribute: attribute, Min: bound}
		if upper {
			numeric.Min, numeric.Max = nil, bound
		}
		filter.Numeric = append(filter.Numeric, numeric)
	case field == "checksum":
		filter.Checksum = &value
	case field == "os_hash_algo":
		filter.HashAlgo = &value
	case field == "os_hash_value":
		filter.HashValue = &value
	default:
		if attribute, ok := imageNumericAttributes[field]; ok {
			filter.Numeric = append(filter.Numeric, equalImageNumber(attribute, value))
			return nil
		}
		addImagePropertyFilter(filter, field, value)
	}
	return nil
}

// equalImageNumber matches nothing for an operand that is not an integer.
func equalImageNumber(attribute app.NumericAttribute, value string) app.NumericFilter {
	bound, err := parseImageSizeFilter(value)
	if err != nil {
		return app.NumericFilter{Attribute: attribute, Min: big.NewInt(1), Max: big.NewInt(0)}
	}
	return app.NumericFilter{Attribute: attribute, Min: bound, Max: bound}
}

func addImagePropertyFilter(filter *app.ListFilter, name, value string) {
	if filter.Properties == nil {
		filter.Properties = make(map[string]string)
	}
	filter.Properties[name] = value
}
