package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2995-L2999
func TestVolumeQoSSpecsListSortWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/qos-specs"
	bravo := createQoSSpecsWire(t, f, collection, "bravo")
	alpha := createQoSSpecsWire(t, f, collection, "alpha")
	charlie := createQoSSpecsWire(t, f, collection, "charlie")
	byID := []string{bravo, alpha, charlie}
	slices.Sort(byID)
	listed := func(query string) []string {
		var page struct {
			QoSSpecs []struct {
				ID string `json:"id"`
			} `json:"qos_specs"`
		}
		body := f.send(t, http.MethodGet, collection+query, "", f.admin, http.StatusOK)
		require.NoError(t, json.Unmarshal(body, &page))
		ids := []string{}
		for _, specs := range page.QoSSpecs {
			ids = append(ids, specs.ID)
		}
		return ids
	}

	ascending := listed("?sort=id:asc")
	descending := listed("?sort=id")
	named := listed("?sort=value:asc")
	oldest := listed("?sort_dir=asc")
	paged := listed("?sort=value:asc&marker=" + alpha + "&limit=1")

	reversed := slices.Clone(byID)
	slices.Reverse(reversed)
	assert.Equal(t, byID, ascending)
	assert.Equal(t, reversed, descending)
	assert.Equal(t, []string{alpha, bravo, charlie}, named)
	assert.Equal(t, []string{bravo, alpha, charlie}, oldest)
	assert.Equal(t, []string{bravo}, paged)
}
