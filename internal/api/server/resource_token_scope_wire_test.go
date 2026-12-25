package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/images.py
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/policy.py#L57-L79
func TestComputeImageProxyKeepsDomainScope(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	domain := issueDomainRoleToken(t, instance, "proxy-domain-admin", adminRoleID)
	image := "/images/" + fixtureImageID

	listStatus, _, list := computeCall(t, instance, domain, http.MethodGet, "/images", "")
	showStatus, _, shown := computeCall(t, instance, domain, http.MethodGet, image, "")
	deleteStatus, _, deleted := computeCall(t, instance, domain, http.MethodDelete, image, "")
	keptStatus, _, kept := computeCall(t, instance, admin, http.MethodGet, image, "")

	assert.Equal(t, http.StatusForbidden, listStatus, "%s", list)
	assert.Equal(t, http.StatusNotFound, showStatus, "%s", shown)
	assert.Equal(t, http.StatusNotFound, deleteStatus, "%s", deleted)
	require.Equal(t, http.StatusOK, keptStatus, "%s", kept)
}
