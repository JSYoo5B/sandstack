package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors_extraspecs.py#L38-L111
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/extra_specs/validators.py#L31-L61
func TestNovaFlavorExtraSpecValidationWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	specs := "/flavors/1/os-extra_specs"
	invalid := `{"extra_specs":{"hw:numa_nodes":2,"hw:cpu_policy":"bogus"}}`

	status, _, body := flavorCall(t, instance, admin, "2.85", http.MethodPost, specs, invalid)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, invalid, string(body))

	for _, test := range []struct {
		name, method, path, body, message string
	}{
		{"create enum", http.MethodPost, specs, invalid,
			"Validation failed; 'bogus' is not one of: dedicated, shared, mixed."},
		{"create number", http.MethodPost, specs, `{"extra_specs":{"hw:numa_nodes":0}}`,
			"Validation failed; '0' is less than the min value of '1'."},
		{"unknown key in known namespace", http.MethodPost, specs, `{"extra_specs":{"hw:bogus":"1"}}`,
			"Validation failed; extra spec 'hw:bogus' does not appear to be a valid extra spec."},
		{"before flavor lookup", http.MethodPost, "/flavors/missing/os-extra_specs",
			`{"extra_specs":{"hw_rng:rate_bytes":"x"}}`, "Validation failed; 'x' is not a valid integer value."},
		{"update", http.MethodPut, specs + "/hw:mem_encryption", `{"hw:mem_encryption":"maybe"}`,
			"Validation failed; 'maybe' is not a valid boolean-like value."},
		{"update before URI mismatch", http.MethodPut, specs + "/other", `{"trait:CUSTOM_X":"maybe"}`,
			"Validation failed; 'maybe' is not one of: required, forbidden."},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := flavorCall(t, instance, admin, "2.86", test.method, test.path, test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	accepted := `{"extra_specs":{"hw:numa_nodes":"2","vendor:anything":"x","plain":"y","resources1:CUSTOM_A":3}}`
	status, _, body = flavorCall(t, instance, admin, "2.86", http.MethodPost, specs, accepted)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, accepted, string(body))
	status, _, body = flavorCall(t, instance, admin, "2.86", http.MethodGet, specs, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"extra_specs":{
		"hw:numa_nodes":"2","hw:cpu_policy":"bogus","vendor:anything":"x","plain":"y","resources1:CUSTOM_A":"3"
	}}`, string(body))
}

func TestGophercloudFlavorExtraSpecValidation(t *testing.T) {
	instance := startServer(t, "")
	ctx := t.Context()
	legacy := adminComputeClient(t, instance, "2.85")
	validating := adminComputeClient(t, instance, "2.86")
	invalid := flavors.ExtraSpecsOpts{"hw:cpu_policy": "bogus"}

	_, err := flavors.CreateExtraSpecs(ctx, validating, "1", invalid).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = flavors.UpdateExtraSpec(ctx, validating, "1", flavors.ExtraSpecsOpts{"hw:cpu_policy": "bogus"}).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	created, err := flavors.CreateExtraSpecs(ctx, validating, "1",
		flavors.ExtraSpecsOpts{"hw:cpu_policy": "dedicated"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "dedicated"}, created)

	legacySpecs, err := flavors.CreateExtraSpecs(ctx, legacy, "1", invalid).Extract()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "bogus"}, legacySpecs)
	shown, err := flavors.GetExtraSpec(ctx, validating, "1", "hw:cpu_policy").Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hw:cpu_policy": "bogus"}, shown)
}
