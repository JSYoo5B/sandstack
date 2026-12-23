package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L92-L139
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/api_utils.py#L69-L84
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L76-L123
func TestCinderRepeatedListParametersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	member := volumePath + "/" + f.project
	admin := volumePath + "/" + f.adminProject
	for _, body := range []string{`{"volume":{"size":1,"name":"first"}}`, `{"volume":{"size":2,"name":"second"}}`} {
		f.send(t, http.MethodPost, member+"/volumes", body, f.owner, http.StatusAccepted)
	}
	const serverFault = `{"computeFault":{"code":500,"message":"The server has either erred or is ` +
		`incapable of performing the requested operation."}}`
	invalid := func(names string) string {
		return `{"badRequest":{"code":400,"message":"Invalid filters ` + names + ` are found in query options."}}`
	}

	for _, test := range []struct {
		name, path, version string
		admin               bool
		status, items       int
		body                string
	}{
		{"first limit wins", "/volumes?limit=1&limit=2", "3.0", false, 200, 1, ""},
		{"first offset wins", "/volumes?offset=1&offset=0", "3.0", false, 200, 2, ""},
		{"later limit is a filter", "/volumes?limit=1&limit=2", "3.31", false, 400, 0, invalid("limit")},
		{"later limit matches no column", "/volumes?limit=1&limit=2", "3.0", true, 200, 0, ""},
		{"unknown filter twice", "/volumes?bogus=1&bogus=2", "3.0", false, 500, 0, serverFault},
		{"third limit", "/snapshots?limit=1&limit=1&limit=1", "3.0", false, 500, 0, serverFault},
		{"backup unknown filter twice", "/backups?a=1&a=1", "3.30", false, 500, 0, serverFault},
		{"unknown filter twice refused", "/volumes?bogus=1&bogus=2", "3.31", false, 400, 0, invalid("bogus,bogus")},
		{"last size wins", "/volumes?size=1&size=2", "3.31", false, 200, 1, ""},
		{"readable value survives", "/volumes?size=1&size=x", "3.31", false, 200, 2, ""},
		{"second name matches nothing", "/volumes?name=first&name=first", "3.0", false, 200, 0, ""},
		{"gated filter keeps second", "/volumes?group_id=x&group_id=y", "3.0", false, 200, 0, ""},
		{"gated filter dropped once", "/volumes?group_id=x", "3.0", false, 200, 3, ""},
		{"every strict bootable checked", "/volumes?bootable=abc&bootable=false", "3.2", false, 400, 0,
			`{"badRequest":{"code":400,"message":"Invalid input received: 'bootable = abc'"}}`},
		{"volume all_tenants last", "/volumes?all_tenants=0&all_tenants=1", "3.0", true, 200, 3, ""},
		{"snapshot all_tenants twice", "/snapshots?all_tenants=1&all_tenants=1", "3.0", true, 200, 0, ""},
		{"first type limit wins", "/types?limit=1&limit=2", "3.0", false, 200, 1, ""},
		{"member type unknown twice", "/types?a=1&a=2", "3.51", false, 500, 0, serverFault},
		{"member type unknown refused", "/types?a=1&a=2", "3.52", false, 400, 0, invalid("a,a")},
		{"member type name twice", "/types?name=a&name=b", "3.51", false, 500, 0, serverFault},
		{"admin type name twice", "/types?name=a&name=b", "3.0", true, 500, 0, serverFault},
		{"admin unknown before name", "/types?name=a&name=b&bogus=1", "3.0", true, 200, 0, ""},
		{"admin is_public last wins", "/types?is_public=x&is_public=None", "3.0", true, 200, 2, ""},
		{"hidden spec precedes marker", "/types?extra_specs=%7B%27secret%27%3A%271%27%7D&sort=id%3Aup", "3.52",
			false, 200, 0, ""},
		{"last extra_specs wins", "/types?extra_specs=%7B%27multiattach%27%3A%271%27%7D" +
			"&extra_specs=%7B%27secret%27%3A%271%27%7D", "3.52", false, 200, 0, ""},
	} {
		headers := map[string]string{
			"X-Auth-Token":          f.owner["X-Auth-Token"],
			"OpenStack-API-Version": "volume " + test.version,
		}
		base := member
		if test.admin {
			headers["X-Auth-Token"], base = f.admin["X-Auth-Token"], admin
		}

		status, _, data := request(t, f.instance, http.MethodGet, base+test.path, "", headers)

		require.Equal(t, test.status, status, "%s: %s", test.name, data)
		if test.body != "" {
			assert.JSONEq(t, test.body, string(data), test.name)
			continue
		}
		var page struct {
			Volumes   []json.RawMessage `json:"volumes"`
			Snapshots []json.RawMessage `json:"snapshots"`
			Types     []json.RawMessage `json:"volume_types"`
		}
		require.NoError(t, json.Unmarshal(data, &page))
		assert.Len(t, append(append(page.Volumes, page.Snapshots...), page.Types...), test.items, test.name)
	}
}
