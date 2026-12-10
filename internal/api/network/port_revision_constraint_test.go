package network

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These vectors execute the pinned WebOb ETagMatcher and Neutron parser AST
// with CPython3.14.10. Only extension availability and BadRequest are supplied
// by the oracle harness; it does not represent an OpenStack deployment.
func TestPortRevisionConstraintSourceOracle(t *testing.T) {
	var vectors []struct {
		Header   string          `json:"header"`
		Revision json.RawMessage `json:"revision"`
		Error    string          `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(portRevisionOracle), &vectors))
	for _, vector := range vectors {
		t.Run(vector.Header, func(t *testing.T) {
			actual, err := parsePortRevisionConstraint(vector.Header)
			if vector.Error != "" {
				var invalid portRevisionConstraintError
				require.ErrorAs(t, err, &invalid)
				assert.EqualError(t, err, vector.Error)
				assert.Nil(t, actual)
			} else if string(vector.Revision) == "null" {
				require.NoError(t, err)
				assert.Nil(t, actual)
			} else {
				require.NoError(t, err)
				require.NotNil(t, actual)
				assert.Equal(t, string(vector.Revision), *actual)
			}
		})
	}
}

func TestPortRevisionConstraintArbitraryPrecisionAndDigitGuard(t *testing.T) {
	value := strings.Repeat("9", 4300)
	actual, err := parsePortRevisionConstraint("revision_number=" + value)
	require.NoError(t, err)
	require.NotNil(t, actual)
	assert.Equal(t, value, *actual)

	_, err = parsePortRevisionConstraint("revision_number=" + value + "9")
	var invalid portRevisionConstraintError
	assert.ErrorAs(t, err, &invalid)
}

const portRevisionOracle = `[
  {
    "header": "",
    "etags": [],
    "revision": null
  },
  {
    "header": "*",
    "etags": null,
    "revision": null
  },
  {
    "header": " * ",
    "etags": [
      " * "
    ],
    "revision": null
  },
  {
    "header": "revision_number=1",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "\"revision_number=1\"",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "W/\"revision_number=1\"",
    "etags": [],
    "revision": null
  },
  {
    "header": "w/\"revision_number=1\"",
    "etags": [
      "w/\"revision_number=1\""
    ],
    "revision": null
  },
  {
    "header": "\"unrelated\"",
    "etags": [
      "unrelated"
    ],
    "revision": null
  },
  {
    "header": "garbage",
    "etags": [
      "garbage"
    ],
    "revision": null
  },
  {
    "header": "revision_number=-1",
    "etags": [
      "revision_number=-1"
    ],
    "revision": -1
  },
  {
    "header": "revision_number=+1",
    "etags": [
      "revision_number=+1"
    ],
    "revision": 1
  },
  {
    "header": "revision_number=1_0",
    "etags": [
      "revision_number=1_0"
    ],
    "revision": 10
  },
  {
    "header": "revision_number=\uff11",
    "etags": [
      "revision_number=\uff11"
    ],
    "revision": 1
  },
  {
    "header": "revision_number= 1",
    "etags": [
      "revision_number= 1"
    ],
    "revision": 1
  },
  {
    "header": "revision_number=1.0",
    "etags": [
      "revision_number=1.0"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "revision_number=",
    "etags": [
      "revision_number="
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "revision_number=1,revision_number=2",
    "etags": [
      "revision_number=1,revision_number=2"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "revision_number=1, revision_number=2",
    "etags": [
      "revision_number=1, revision_number=2"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "\"revision_number=1\", \"revision_number=2\"",
    "etags": [
      "revision_number=1",
      "revision_number=2"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Multiple revision_number etags are not supported.."
  },
  {
    "header": "\"revision_number=1\",\"revision_number=2\"",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "W/\"revision_number=1\", \"revision_number=2\"",
    "etags": [
      "revision_number=2"
    ],
    "revision": 2
  },
  {
    "header": "\"unrelated\", revision_number=2",
    "etags": [
      "unrelated"
    ],
    "revision": null
  },
  {
    "header": "revision_number=2, \"unrelated\"",
    "etags": [
      "unrelated"
    ],
    "revision": null
  },
  {
    "header": "revision_number=1revision_number=2",
    "etags": [
      "revision_number=1revision_number=2"
    ],
    "revision": 1
  },
  {
    "header": "Revision_number=1",
    "etags": [
      "Revision_number=1"
    ],
    "revision": null
  },
  {
    "header": "\"revision_number=1\" garbage",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "junk \"revision_number=1\"",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "\"revision_number=1\", *",
    "etags": [
      "revision_number=1"
    ],
    "revision": 1
  },
  {
    "header": "revision_number=\u001c1\u001c",
    "etags": [
      "revision_number=\u001c1\u001c"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "revision_number=0x10",
    "etags": [
      "revision_number=0x10"
    ],
    "error_type": "BadRequest",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "\"revision_number=1\\\"\"",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "\"revision_number=1\\\"",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "\"revision_number=1\\\\\"",
    "error": "Bad if-match request: Revision number etag must be in the format of revision_number=<int>."
  },
  {
    "header": "\u001c\"revision_number=3\"",
    "revision": 3
  },
  {
    "header": "\"revision_number=1\n\"",
    "revision": null
  },
  {
    "header": "\"revision_number=1\",\u2000\"revision_number=2\"",
    "error": "Bad if-match request: Multiple revision_number etags are not supported.."
  },
  {
    "header": "\"revision_number=1\" \"revision_number=1\"",
    "error": "Bad if-match request: Multiple revision_number etags are not supported.."
  }
]
`
