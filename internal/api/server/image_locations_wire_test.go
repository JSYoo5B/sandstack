package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1484-L1503
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/image.py#L212-L221
func TestImageLocationsListWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	service := imagePolicyToken(t, instance, tokenProjectID(t, owner), "service")
	admin := imagePolicyToken(t, instance, tokenProjectID(t, second), "admin")
	queuedID := createPolicyImage(t, instance, owner.Token(), `{"name":"queued"}`)
	fixture := imagesPath + "/" + fixtureImageID + "/locations"
	queued := imagesPath + "/" + queuedID + "/locations"

	serviceStatus, serviceBody := imagePolicySend(t, instance, http.MethodGet, fixture, "", service, nil)
	adminStatus, adminBody := imagePolicySend(t, instance, http.MethodGet, fixture, "", admin, nil)
	queuedStatus, queuedBody := imagePolicySend(t, instance, http.MethodGet, queued, "", service, nil)
	memberStatus, memberBody := imagePolicySend(t, instance, http.MethodGet, queued, "", owner.Token(), nil)
	hiddenStatus, hiddenBody := imagePolicySend(t, instance, http.MethodGet, queued, "", second.Token(), nil)
	missingStatus, missingBody := imagePolicySend(t, instance, http.MethodGet,
		imagesPath+"/missing/locations", "", service, nil)

	require.Equal(t, http.StatusOK, serviceStatus, "%s", serviceBody)
	assert.JSONEq(t,
		`[{"url": "file:///var/lib/glance/images/`+fixtureImageID+`", "metadata": {}}]`,
		string(serviceBody))
	require.Equal(t, http.StatusOK, adminStatus, "%s", adminBody)
	assert.JSONEq(t, string(serviceBody), string(adminBody))
	require.Equal(t, http.StatusOK, queuedStatus, "%s", queuedBody)
	assert.JSONEq(t, `[]`, string(queuedBody))
	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.Equal(t,
		"403 Forbidden\n\nYou are not authorized to complete fetch_image_location action.\n\n   ",
		string(memberBody))
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, "No image found with ID "+queuedID, glanceErrorMessage(t, hiddenBody))
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.Equal(t, "No image found with ID missing", glanceErrorMessage(t, missingBody))
}
