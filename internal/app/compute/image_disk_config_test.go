package compute

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Python lower expands capital dotted I, so it must not become ASCII "i".
// Python strip also removes the four information-separator control characters.
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/utils.py#L517-L523
// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L226
func TestImageDiskConfigUsesPythonWhitespaceAndASCIIKeywords(t *testing.T) {
	for _, test := range []struct {
		value    string
		disabled bool
		auto     bool
	}{
		{"\x1cdisabled\x1f", true, false},
		{"DİSABLED", false, false},
		{"\x1cYES\x1f", false, true},
		{" \tDiSaBlEd\r\n", true, false},
		{"\u2007TRUE\u0085", false, true},
		{"\x1dON\x1e", false, true},
		{"disabled\u200b", false, false},
		{"", false, false},
		{"arbitrary", false, false},
		{"0", false, false},
	} {
		t.Run(test.value, func(t *testing.T) {
			properties := map[string]string{"auto_disk_config": test.value}

			assert.Equal(t, test.disabled, autoDiskConfigDisabled(properties))
			assert.Equal(t, test.auto, boolFromString(test.value))
		})
	}
}
