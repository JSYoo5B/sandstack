package compute

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L200-L241
func TestServerListLimitUsesPythonIntegersAndCapsLargePositiveValues(t *testing.T) {
	for _, test := range []struct {
		raw   string
		want  int
		fault string
	}{
		{"0", 0, ""}, {"-0", 0, ""}, {"+1", 1, ""}, {"00_1", 1, ""},
		{"١", 1, ""}, {" \t２\u00a0", 2, ""}, {"1000", 1000, ""},
		{"1001", 1000, ""}, {strings.Repeat("9", 80), 1000, ""},
		{"", 0, "Invalid input received: limit must be an integer"},
		{"1.0", 0, "Invalid input received: limit must be an integer"},
		{"1__0", 0, "Invalid input received: limit must be an integer"},
		{"0x10", 0, "Invalid input received: limit must be an integer"},
		{"\x1c1", 0, "Invalid input received: limit must be an integer"},
		{"-1", 0, "Invalid input received: limit must be >= 0"},
		{"-999999999999999999999", 0, "Invalid input received: limit must be >= 0"},
	} {
		t.Run(test.raw, func(t *testing.T) {
			limit, fault := parseServerListLimit(test.raw)

			assert.Equal(t, test.want, limit)
			assert.Equal(t, test.fault, fault)
		})
	}
}
