package network

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Vectors execute the pinned Neutron sanitizer and validator AST against
// CPython 3.14.10 and netaddr 1.3.0. Null's route-level regeneration behavior
// precedes the sanitizer and is asserted separately.
func TestCreatePortMACMatchesSourceOracle(t *testing.T) {
	var vectors []struct {
		Input      json.RawMessage `json:"input"`
		Converted  string          `json:"converted"`
		Validation *string         `json:"validation"`
		ErrorType  string          `json:"error_type"`
	}
	require.NoError(t, json.Unmarshal([]byte(createPortMACSourceVectors), &vectors))
	for _, vector := range vectors {
		t.Run(string(vector.Input), func(t *testing.T) {
			actual, err := parseCreatePortMAC(vector.Input)
			if string(vector.Input) == "null" {
				require.NoError(t, err)
				require.NotNil(t, actual)
				assert.Empty(t, *actual)
			} else if vector.ErrorType != "" {
				var conversion portMACConversionError
				assert.ErrorAs(t, err, &conversion)
				assert.Nil(t, actual)
			} else if vector.Validation != nil {
				var invalid portMACRequestError
				require.ErrorAs(t, err, &invalid)
				assert.EqualError(t, err, "Invalid input for mac_address. Reason: "+*vector.Validation+".")
				assert.Nil(t, actual)
			} else {
				require.NoError(t, err)
				require.NotNil(t, actual)
				assert.Equal(t, vector.Converted, *actual)
			}
		})
	}
}

func TestCreatePortMACOmissionAndConversionBounds(t *testing.T) {
	omitted, err := parseCreatePortMAC(nil)
	require.NoError(t, err)
	assert.Nil(t, omitted)
	for _, raw := range []string{`"18446744073709551616"`, `"-1"`, `"\u001c1\u001c"`} {
		_, err := parseCreatePortMAC(json.RawMessage(raw))
		var invalid portMACRequestError
		assert.ErrorAs(t, err, &invalid, raw)
	}
	for _, raw := range []string{`-1`, `18446744073709551616`, `"00:01:00:00:00:00:00:00"`} {
		_, err := parseCreatePortMAC(json.RawMessage(raw))
		var conversion portMACConversionError
		assert.ErrorAs(t, err, &conversion, raw)
	}
}

func TestCreatePortMACPythonDecimalDigitGuard(t *testing.T) {
	within, err := json.Marshal(strings.Repeat("0", 4299) + "1")
	require.NoError(t, err)
	actual, err := parseCreatePortMAC(within)
	require.NoError(t, err)
	require.NotNil(t, actual)
	assert.Equal(t, "00:00:00:00:00:01", *actual)

	beyond, err := json.Marshal(strings.Repeat("0", 4300) + "1")
	require.NoError(t, err)
	_, err = parseCreatePortMAC(beyond)
	var invalid portMACRequestError
	assert.ErrorAs(t, err, &invalid)
}

const createPortMACSourceVectors = `[
  {
    "input": "FA:16:3E:00:00:AA",
    "converted": "fa:16:3e:00:00:aa",
    "validation": null
  },
  {
    "input": "fa-16-3e-00-00-aa",
    "converted": "fa:16:3e:00:00:aa",
    "validation": null
  },
  {
    "input": "fa16.3e00.00aa",
    "converted": "fa:16:3e:00:00:aa",
    "validation": null
  },
  {
    "input": "fa163e0000aa",
    "converted": "fa:16:3e:00:00:aa",
    "validation": null
  },
  {
    "input": "1:2:3:4:5:6",
    "converted": "01:02:03:04:05:06",
    "validation": null
  },
  {
    "input": "1:2:3",
    "converted": "00:01:00:02:00:03",
    "validation": null
  },
  {
    "input": "abcde:12345",
    "converted": "0a:bc:de:01:23:45",
    "validation": null
  },
  {
    "input": "117965411581",
    "converted": "11:79:65:41:15:81",
    "validation": null
  },
  {
    "input": "+117965411581",
    "converted": "00:1b:77:49:54:fd",
    "validation": null
  },
  {
    "input": "1_179_654_115_81",
    "converted": "00:1b:77:49:54:fd",
    "validation": null
  },
  {
    "input": " 117965411581 ",
    "converted": "00:1b:77:49:54:fd",
    "validation": null
  },
  {
    "input": "fa:16:3e:00:00:aa\n",
    "converted": "fa:16:3e:00:00:aa",
    "validation": null
  },
  {
    "input": "fa:16:3e:00:00:aa\t",
    "converted": "fa:16:3e:00:00:aa\t",
    "validation": "'fa:16:3e:00:00:aa\t' is not a valid MAC address"
  },
  {
    "input": "",
    "converted": "",
    "validation": "'' is not a valid MAC address"
  },
  {
    "input": null,
    "error_type": "TypeError",
    "error": "None is not str() or unicode()!"
  },
  {
    "input": 0,
    "converted": "00:00:00:00:00:00",
    "validation": "'00:00:00:00:00:00' is not a valid MAC address"
  },
  {
    "input": 1,
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": true,
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": false,
    "converted": "00:00:00:00:00:00",
    "validation": "'00:00:00:00:00:00' is not a valid MAC address"
  },
  {
    "input": 1.9,
    "error_type": "TypeError",
    "error": "1.9 is not str() or unicode()!"
  },
  {
    "input": -0.5,
    "error_type": "TypeError",
    "error": "-0.5 is not str() or unicode()!"
  },
  {
    "input": -1.1,
    "error_type": "TypeError",
    "error": "-1.1 is not str() or unicode()!"
  },
  {
    "input": [],
    "error_type": "TypeError",
    "error": "[] is not str() or unicode()!"
  },
  {
    "input": {},
    "error_type": "TypeError",
    "error": "{} is not str() or unicode()!"
  },
  {
    "input": [
      1
    ],
    "error_type": "TypeError",
    "error": "[1] is not str() or unicode()!"
  },
  {
    "input": {
      "x": 1
    },
    "error_type": "TypeError",
    "error": "{'x': 1} is not str() or unicode()!"
  },
  {
    "input": 281474976710655,
    "converted": "ff:ff:ff:ff:ff:ff",
    "validation": "'ff:ff:ff:ff:ff:ff' is not a valid MAC address"
  },
  {
    "input": 281474976710656,
    "error_type": "IndexError",
    "error": "integer out of bounds: '0x1000000000000'!"
  },
  {
    "input": 18446744073709551615,
    "error_type": "IndexError",
    "error": "integer out of bounds: '0xffffffffffffffff'!"
  },
  {
    "input": 18446744073709551616,
    "error_type": "TypeError",
    "error": "18446744073709551616 is not str() or unicode()!"
  },
  {
    "input": "00:00:00:00:00:00",
    "converted": "00:00:00:00:00:00",
    "validation": "'00:00:00:00:00:00' is not a valid MAC address"
  },
  {
    "input": "ff:ff:ff:ff:ff:ff",
    "converted": "ff:ff:ff:ff:ff:ff",
    "validation": "'ff:ff:ff:ff:ff:ff' is not a valid MAC address"
  },
  {
    "input": "01:00:5e:00:00:01",
    "converted": "01:00:5e:00:00:01",
    "validation": null
  },
  {
    "input": "00:00:00:00:00:00:00:01",
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": "0000.0000.0000.0001",
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": "281474976710656",
    "error_type": "IndexError",
    "error": "integer out of bounds: '0x1000000000000'!"
  },
  {
    "input": "18446744073709551615",
    "error_type": "IndexError",
    "error": "integer out of bounds: '0xffffffffffffffff'!"
  },
  {
    "input": 1.0,
    "error_type": "TypeError",
    "error": "1.0 is not str() or unicode()!"
  },
  {
    "input": 1e+100,
    "error_type": "TypeError",
    "error": "1e+100 is not str() or unicode()!"
  },
  {
    "input": -1,
    "error_type": "TypeError",
    "error": "-1 is not str() or unicode()!"
  },
  {
    "input": "-1",
    "converted": "-1",
    "validation": "'-1' is not a valid MAC address"
  },
  {
    "input": "-0",
    "converted": "00:00:00:00:00:00",
    "validation": "'00:00:00:00:00:00' is not a valid MAC address"
  },
  {
    "input": "-00",
    "converted": "00:00:00:00:00:00",
    "validation": "'00:00:00:00:00:00' is not a valid MAC address"
  },
  {
    "input": "ff:ff:ff:ff:ff:ff:ff:ff",
    "error_type": "IndexError",
    "error": "integer out of bounds: '0xffffffffffffffff'!"
  },
  {
    "input": "00:01:00:00:00:00:00:00",
    "error_type": "IndexError",
    "error": "integer out of bounds: '0x1000000000000'!"
  },
  {
    "input": "0000000000000001",
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": "1234567890123",
    "converted": "01:1f:71:fb:04:cb",
    "validation": null
  },
  {
    "input": "281474976710654",
    "converted": "ff:ff:ff:ff:ff:fe",
    "validation": null
  },
  {
    "input": "\u001c1\u001c",
    "converted": "\u001c1\u001c",
    "validation": "'\u001c1\u001c' is not a valid MAC address"
  },
  {
    "input": "\uff11",
    "converted": "00:00:00:00:00:01",
    "validation": null
  },
  {
    "input": "\u00b9",
    "converted": "\u00b9",
    "validation": "'\u00b9' is not a valid MAC address"
  },
  {
    "input": "fa:16:3e:00:00:aa\n\n",
    "converted": "fa:16:3e:00:00:aa\n\n",
    "validation": "'fa:16:3e:00:00:aa\n\n' is not a valid MAC address"
  }
]
`
