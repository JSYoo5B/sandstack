package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2366-L2374
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3075-L3083
func TestVolumeFiltersKeepUnreadableLiteralsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/volumes"
	created := f.send(t, http.MethodPost, base, `{"volume":{"size":1,"description":"[draft] notes"}}`,
		f.admin, http.StatusAccepted)
	id := createdResourceID(t, "volume", created)

	for _, test := range []struct {
		query url.Values
		want  []string
	}{
		{url.Values{"display_description": {"[draft] notes"}}, []string{id}},
		{url.Values{"display_description": {"[draft"}}, []string{}},
		{url.Values{"display_description": {"['[draft] notes', 'other']"}}, []string{id}},
		{url.Values{"display_description~": {"[draft"}}, []string{id}},
		{url.Values{"display_description~": {"[final"}}, []string{}},
		{url.Values{"availability_zone": {"nova", "[other"}}, []string{}},
		{url.Values{"availability_zone": {"'nova'", "[other"}}, []string{id}},
		{url.Values{"host": {"[]"}}, []string{id}},
		{url.Values{"host": {"{}"}}, []string{id}},
		{url.Values{"host": {"0"}}, []string{id}},
		{url.Values{"cluster_name": {"()"}}, []string{id}},
		{url.Values{"host": {"[other"}}, []string{}},
	} {
		data := f.send(t, http.MethodGet, base+"?"+test.query.Encode(), "", f.admin, http.StatusOK)

		assert.Equal(t, test.want, listedIDs(t, data, "volumes"), test.query.Encode())
	}
	for _, query := range []url.Values{
		{"host": {"['sandstack']"}}, {"host": {"7"}}, {"cluster_name": {"{'a': 1}"}},
	} {
		data := f.send(t, http.MethodGet, base+"?"+query.Encode(), "", f.admin, http.StatusBadRequest)

		var fault map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &fault))
		assert.Equal(t, "The server could not comply with the request since it is either malformed or otherwise incorrect.",
			fault["badRequest"].Message, query.Encode())
	}
}
