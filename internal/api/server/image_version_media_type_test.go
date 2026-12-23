package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestImageVersionByMediaTypeWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, test := range []struct {
		path, accept string
		status       int
	}{
		{"/image/images", "application/vnd.openstack.images-v2", http.StatusOK},
		{"/image/images", "application/vnd.openstack.images-v2.17;q=1", http.StatusOK},
		{"/image/images", "application/vnd.openstack.images-v3", http.StatusMultipleChoices},
		{"/image/v2/images", "application/vnd.openstack.images-v2.8", http.StatusMultipleChoices},
		{"/image/v2/images", "application/vnd.openstack.images-v2;q=0.5", http.StatusMultipleChoices},
		{"/image/v2/images", "application/vnd.openstack.images-v2, application/json", http.StatusMultipleChoices},
		{"/image/v2/images", "application/vnd.openstack.images-v2", http.StatusNotFound},
		{"/image/v2/images", "application/json, application/vnd.openstack.images-v3", http.StatusOK},
		{"/image/v2/images", "application/vnd.openstack.images-v3 broken", http.StatusOK},
		{"/image/versions", "application/vnd.openstack.images-v3", http.StatusOK},
		{"/image", "application/vnd.openstack.images-v3", http.StatusMultipleChoices},
	} {
		status, _, body := request(t, instance, http.MethodGet, test.path, "",
			map[string]string{"X-Auth-Token": token, "Accept": test.accept})

		assert.Equal(t, test.status, status, "%s %s: %s", test.path, test.accept, body)
	}
}
