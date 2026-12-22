package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type portTagsCreateOpts struct {
	ports.CreateOpts
	Tags []string `json:"tags"`
}

func (opts portTagsCreateOpts) ToPortCreateMap() (map[string]any, error) {
	return gophercloud.BuildRequestBody(opts, "port")
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L71-L77
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/plugins/ml2/extensions/tag_ports_during_bulk_creation.py#L51-L58
func TestGophercloudCreatesNeutronPortWithTags(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client := resources.service
	ctx := t.Context()
	tags := []string{"red", "blue", ""}

	created, err := ports.Create(ctx, client, portTagsCreateOpts{
		CreateOpts: ports.CreateOpts{NetworkID: resources.networkID, Name: "tagged-at-create"},
		Tags:       tags,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, []string{"", "blue", "red"}, created.Tags)
	read, err := ports.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created, read)
	listedTags, err := attributestags.List(ctx, client, "ports", created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Tags, listedTags)
	pages, err := ports.List(client, ports.ListOpts{
		NetworkID: resources.networkID, Tags: "blue,red",
	}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*created}, listed)

	empty, err := ports.Create(ctx, client, portTagsCreateOpts{
		CreateOpts: ports.CreateOpts{NetworkID: resources.networkID},
		Tags:       []string{},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{}, empty.Tags)
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/plugins/ml2/extensions/tag_ports_during_bulk_creation.py#L51-L58
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/validators/__init__.py#L318-L353
func TestGophercloudCreatesNeutronPortWithMoreThanFiftyTags(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	client := resources.service
	ctx := t.Context()
	tags := make([]string, 51)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%02d", i)
	}

	created, err := ports.Create(ctx, client, portTagsCreateOpts{
		CreateOpts: ports.CreateOpts{NetworkID: resources.networkID},
		Tags:       tags,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, tags, created.Tags)
	listed, err := attributestags.List(ctx, client, "ports", created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, tags, listed)
}

// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/validators/__init__.py#L194-L211
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/validators/__init__.py#L318-L353
// https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/attributes.py#L229-L238
func TestNeutronInlinePortTagsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	tooLong := strings.Repeat("x", 256)
	for _, tc := range []struct {
		name   string
		value  string
		reason string
	}{
		{"null", `null`, "'None' is not a list"},
		{"string", `"red"`, "'red' is not a list"},
		{"duplicate", `["red","red"]`, "Duplicate items in the list: 'red'"},
		{"nonstring", `[42]`, "'42' is not a valid string"},
		{"oversize", fmt.Sprintf(`[%q]`, tooLong), "'" + tooLong + "' exceeds maximum length of 255"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"port":{"network_id":%q,"tags":%s}}`, resources.networkID, tc.value)

			status, headers, body := request(t, instance, http.MethodPost, portsPath, payload, auth)

			requireJSON(t, headers)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"HTTPBadRequest","message":%q,"detail":""}}`,
				"Invalid input for tags. Reason: "+tc.reason+"."), string(body))
		})
	}
	pages, err := ports.List(resources.service, ports.ListOpts{NetworkID: resources.networkID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)

	validTags := []string{"", "  ", " padded ", strings.Repeat("界", 255)}
	encoded, err := json.Marshal(validTags)
	require.NoError(t, err)
	payload := fmt.Sprintf(`{"port":{"network_id":%q,"name":"original","tags":%s}}`,
		resources.networkID, encoded)
	status, headers, body := request(t, instance, http.MethodPost, portsPath, payload, auth)

	requireJSON(t, headers)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Port struct {
			ID       string       `json:"id"`
			Tags     []string     `json:"tags"`
			FixedIPs []wirePortIP `json:"fixed_ips"`
		} `json:"port"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, validTags, created.Port.Tags)
	assert.Equal(t, []wirePortIP{{SubnetID: resources.subnetID, IPAddress: "10.66.0.2"}}, created.Port.FixedIPs)
	before, err := ports.Get(t.Context(), resources.service, created.Port.ID).Extract()
	require.NoError(t, err)

	status, headers, body = request(t, instance, http.MethodPut, portsPath+"/"+created.Port.ID,
		`{"port":{"tags":[],"name":"changed"}}`, auth)

	requireJSON(t, headers)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assertPortNeutronError(t, body, "HTTPBadRequest")
	after, err := ports.Get(t.Context(), resources.service, created.Port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
