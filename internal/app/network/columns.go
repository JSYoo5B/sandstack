package network

import (
	"errors"
	"math"
	"unicode/utf8"
)

const (
	maximumBindingHost = 255
	maximumMetainfo    = 4096
)

// ErrColumnOverflow reports a value that Neutron's API accepts and its
// database cannot hold.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/models_v2.py
var ErrColumnOverflow = errors.New("value does not fit its database column")

func fitsColumn(value *int) error {
	if value != nil && (*value > math.MaxInt32 || *value < math.MinInt32) {
		return ErrColumnOverflow
	}
	return nil
}

func fitsText(value string, limit int) error {
	if utf8.RuneCountInString(value) > limit {
		return ErrColumnOverflow
	}
	return nil
}
