package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceIntegerFiltersUsePythonUnicode16Digits(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	network, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	created, err := subnets.Create(t.Context(), network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, Name: "unicode-integer-selection",
		CIDR: "198.18.77.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	image, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	t.Run("Neutron IP version", func(t *testing.T) {
		read := func(value string) []subnets.Subnet {
			t.Helper()
			var page struct {
				Subnets []subnets.Subnet `json:"subnets"`
			}
			query := url.Values{"id": {created.ID}, "ip_version": {value}}
			response, err := network.Get(t.Context(), network.ServiceURL("subnets")+"?"+query.Encode(), &page, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, response.StatusCode)
			return page.Subnets
		}
		baseline := read("4")
		require.Equal(t, []subnets.Subnet{*created}, baseline)
		assert.Equal(t, baseline, read(string(rune(0x10D40+4))))
		query := url.Values{"id": {created.ID}, "ip_version": {string(rune(0x11DE0 + 4))}}
		_, err := network.Get(t.Context(), network.ServiceURL("subnets")+"?"+query.Encode(), nil, nil)
		require.Error(t, err)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	})
	t.Run("Glance minimum size", func(t *testing.T) {
		read := func(value string) []images.Image {
			t.Helper()
			var page struct {
				Images []images.Image `json:"images"`
			}
			query := url.Values{"size_min": {value}}
			response, err := image.Get(t.Context(), image.ServiceURL("images")+"?"+query.Encode(), &page, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, response.StatusCode)
			return page.Images
		}
		baseline := read("1")
		require.NotEmpty(t, baseline)
		assert.Equal(t, baseline, read(string(rune(0x10D40+1))))
		query := url.Values{"size_min": {string(rune(0x11DE0 + 1))}}
		_, err := image.Get(t.Context(), image.ServiceURL("images")+"?"+query.Encode(), nil, nil)
		require.Error(t, err)
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	})
}
