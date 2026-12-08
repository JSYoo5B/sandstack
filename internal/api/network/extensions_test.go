package network

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/extensions.py#L454-L492
// https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/extensions.py#L126-L130
func TestListExtensionsKeepsNeutronLoadOrder(t *testing.T) {
	recorder := httptest.NewRecorder()

	listExtensions(recorder, httptest.NewRequest(http.MethodGet, Path+"/extensions", nil), "project")

	require.Equal(t, http.StatusOK, recorder.Code)
	var listed struct {
		Extensions []extensionBody `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &listed))
	aliases := make([]string, len(listed.Extensions))
	for i, item := range listed.Extensions {
		aliases[i] = item.Alias
		assert.NotNil(t, item.Links, item.Alias)
	}
	assert.Equal(t, []string{
		"allowed-address-pairs",
		"availability_zone",
		"extra_dhcp_opt",
		"extraroute",
		"extraroute-atomic",
		"floating-ip-router-writable",
		"ip-substring-filtering",
		"router",
		"ext-gw-mode",
		"network_availability_zone",
		"port-security",
		"project-id",
		"router_availability_zone",
		"port-security-groups-filtering",
		"security-group",
		"standard-attr-description",
		"stateful-security-group",
		"standard-attr-tag",
	}, aliases)
}

func TestShowExtensionByAlias(t *testing.T) {
	show := func(alias string) *httptest.ResponseRecorder {
		routeContext := chi.NewRouteContext()
		routeContext.URLParams.Add("alias", alias)
		request := httptest.NewRequest(http.MethodGet, Path+"/extensions/"+alias, nil)
		request = request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext))
		recorder := httptest.NewRecorder()
		showExtension(recorder, request, "project")
		return recorder
	}

	known := show("port-security")
	dhcp := show("extra_dhcp_opt")
	omitted := show("external-net")

	assert.Equal(t, http.StatusOK, known.Code)
	assert.JSONEq(t, `{"extension":{"name":"Port Security","alias":"port-security",`+
		`"description":"Provides port security","updated":"2012-07-23T10:00:00-00:00","links":[]}}`,
		known.Body.String())

	// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L58-L86
	require.Equal(t, http.StatusOK, dhcp.Code)
	assert.JSONEq(t, `{"extension":{"name":"Neutron Extra DHCP options","alias":"extra_dhcp_opt",`+
		`"description":"Extra options configuration for DHCP. `+
		`For example PXE boot options to DHCP clients can `+
		`be specified (e.g. tftp-server, server-ip-address, bootfile-name)",`+
		`"updated":"2013-03-17T12:00:00-00:00","links":[]}}`, dhcp.Body.String())

	assert.Equal(t, http.StatusNotFound, omitted.Code)
	assert.JSONEq(t, `{"NeutronError":{"type":"HTTPNotFound",`+
		`"message":"Extension with alias external-net does not exist","detail":""}}`, omitted.Body.String())
}
