package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/etc/cinder/api-paste.ini
func TestRequestBodySizeLimitWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	headers := map[string]string{"X-Auth-Token": provider.Token()}

	for _, path := range []string{
		volumePath + "/" + projectID + "/volumes",
		computePath + "/" + projectID + "/os-keypairs",
	} {
		for size, tooLarge := range map[int]bool{114688: false, 114689: true} {
			body := `{"unknown":"` + strings.Repeat("a", size-len(`{"unknown":""}`)) + `"}`

			status, _, data := request(t, instance, http.MethodPost, path, body, headers)

			assert.Equal(t, tooLarge, status == http.StatusRequestEntityTooLarge, "%s %d %d %s",
				path, size, status, data[:min(len(data), 200)])
		}
	}
}
