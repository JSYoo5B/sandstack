package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L786-L929
func TestNovaCreateChecksImageAgainstFlavorWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	create := `{"server":{"name":"limited","flavorRef":"1","imageRef":"` + fixtureImageID + `"}}`
	tests := []struct {
		patch, message string
	}{
		{`[{"op":"replace","path":"/min_ram","value":513}]`, "Flavor's memory is too small for requested image."},
		{`[{"op":"replace","path":"/min_disk","value":2}]`, "Flavor's disk is smaller than the minimum size " +
			"specified in image metadata. Flavor disk is 1073741824 bytes, minimum size is 2147483648 bytes."},
		{`[{"op":"add","path":"/img_config_drive","value":"always"}]`,
			"Image's config drive option 'always' is invalid"},
	}
	undo := []string{
		`[{"op":"replace","path":"/min_ram","value":0}]`,
		`[{"op":"replace","path":"/min_disk","value":0}]`,
		`[{"op":"remove","path":"/img_config_drive"}]`,
	}
	patch := func(document string) {
		status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID, document,
			map[string]string{"X-Auth-Token": member, "Content-Type": "application/openstack-images-v2.1-json-patch"})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	for i, test := range tests {
		patch(test.patch)

		status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, "/servers", create)

		if strings.HasPrefix(test.message, "Image's config drive") {
			require.Equal(t, http.StatusInternalServerError, status, "%s", body)
			assert.Contains(t, string(body), "nova.exception.InvalidImageConfigDrive")
		} else {
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"badRequest":{"code":400,"message":%q}}`, test.message), string(body))
		}
		patch(undo[i])
	}
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, "/servers", create)
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}
