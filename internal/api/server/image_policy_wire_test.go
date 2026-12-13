package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const imagePatchMedia = "application/openstack-images-v2.1-json-patch"

func imagePolicyToken(t *testing.T, instance *httptest.Server, projectID, roleName string) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/users", fmt.Sprintf(
		`{"user":{"name":%q,"domain_id":"default","password":%q}}`, "image-"+roleName+"-"+projectID, grantUserPassword))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var user struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(data, &user))
	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/roles?name="+roleName, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var roles struct {
		Roles []struct {
			ID string `json:"id"`
		} `json:"roles"`
	}
	require.NoError(t, json.Unmarshal(data, &roles))
	require.Len(t, roles.Roles, 1)
	status, data = keystoneRequest(t, instance, admin, http.MethodPut,
		"/projects/"+projectID+"/users/"+user.User.ID+"/roles/"+roles.Roles[0].ID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, headers, data := request(t, instance, http.MethodPost, identityPath+"/auth/tokens", fmt.Sprintf(
		`{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":%q,"password":%q}}},`+
			`"scope":{"project":{"id":%q}}}}`, user.User.ID, grantUserPassword, projectID), nil)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	require.NotEmpty(t, headers.Get("X-Subject-Token"))
	return headers.Get("X-Subject-Token")
}

func imagePolicySend(
	t *testing.T, instance *httptest.Server, method, path, body, token string, headers map[string]string,
) (int, []byte) {
	t.Helper()
	all := map[string]string{"X-Auth-Token": token}
	for name, value := range headers {
		all[name] = value
	}
	status, _, data := request(t, instance, method, path, body, all)
	return status, data
}

func createPolicyImage(t *testing.T, instance *httptest.Server, token, body string) string {
	t.Helper()
	status, data := imagePolicySend(t, instance, http.MethodPost, imagesPath, body, token, nil)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var image struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &image))
	return image.ID
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/image.py
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L84-L88
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/exception.py#L108-L109
func TestImageReaderWritesRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	projectID := tokenProjectID(t, owner)
	reader := imagePolicyToken(t, instance, projectID, "reader")
	imageID := createPolicyImage(t, instance, owner.Token(), `{"name":"policy","visibility":"shared"}`)
	imageURL := imagesPath + "/" + imageID
	status, baseline := imagePolicySend(t, instance, http.MethodGet, imageURL, "", owner.Token(), nil)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	patch := map[string]string{"Content-Type": imagePatchMedia}

	for _, test := range []struct {
		name, method, path, body, action string
		headers                          map[string]string
	}{
		{"create", http.MethodPost, imagesPath, `{"name":"reader"}`, "add_image", nil},
		{"update", http.MethodPatch, imageURL, `[{"op":"replace","path":"/name","value":"x"}]`, "modify_image", patch},
		{"delete", http.MethodDelete, imageURL, "", "delete_image", nil},
		{"tag", http.MethodPut, imageURL + "/tags/reader", "", "modify_image", nil},
		{"deactivate", http.MethodPost, imageURL + "/actions/deactivate", "", "deactivate", nil},
		{"download", http.MethodGet, imageURL + "/file", "", "download_image", nil},
		{"member", http.MethodPost, imageURL + "/members", `{"member":"another"}`, "add_member", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := imagePolicySend(t, instance, test.method, test.path, test.body, reader, test.headers)

			assert.Equal(t, http.StatusForbidden, status)
			assert.Equal(t,
				"403 Forbidden\n\nYou are not authorized to complete "+test.action+" action.\n\n   ",
				string(body))
		})
	}

	status, shown := imagePolicySend(t, instance, http.MethodGet, imageURL, "", reader, nil)
	listStatus, listed := imagePolicySend(t, instance, http.MethodGet, imagesPath, "", reader, nil)
	_, current := imagePolicySend(t, instance, http.MethodGet, imageURL, "", owner.Token(), nil)
	assert.Equal(t, http.StatusOK, status, "%s", shown)
	assert.Equal(t, http.StatusOK, listStatus, "%s", listed)
	assert.Contains(t, string(listed), imageID)
	assert.JSONEq(t, string(baseline), string(current))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L84-L88
func TestImageForbiddenJSONBodyWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")

	status, body := imagePolicySend(t, instance, http.MethodPost, imagesPath, `{"name":"reader"}`, reader,
		map[string]string{"Accept": "application/json"})

	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, `{
		"message": "You are not authorized to complete add_image action.<br /><br />\n\n\n",
		"code": "403 Forbidden",
		"title": "Forbidden"
	}`, string(body))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/utils.py#L44-L48
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L588-L625
func TestImageAdminAccessesAnotherProjectWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	admin := imagePolicyToken(t, instance, tokenProjectID(t, second), "admin")
	imageID := createPolicyImage(t, instance, owner.Token(), `{"name":"private","visibility":"private"}`)
	imageURL := imagesPath + "/" + imageID

	memberStatus, memberBody := imagePolicySend(t, instance, http.MethodGet, imageURL, "", second.Token(), nil)
	showStatus, shown := imagePolicySend(t, instance, http.MethodGet, imageURL, "", admin, nil)
	listStatus, listed := imagePolicySend(t, instance, http.MethodGet, imagesPath, "", admin, nil)
	updateStatus, updated := imagePolicySend(t, instance, http.MethodPatch, imageURL,
		`[{"op":"replace","path":"/name","value":"renamed"}]`, admin,
		map[string]string{"Content-Type": imagePatchMedia})
	publicStatus, published := imagePolicySend(t, instance, http.MethodPatch, imageURL,
		`[{"op":"replace","path":"/visibility","value":"public"}]`, admin,
		map[string]string{"Content-Type": imagePatchMedia})
	deleteStatus, deleted := imagePolicySend(t, instance, http.MethodDelete, imageURL, "", admin, nil)
	missingStatus, _ := imagePolicySend(t, instance, http.MethodGet, imageURL, "", owner.Token(), nil)

	assert.Equal(t, http.StatusNotFound, memberStatus)
	assert.Equal(t, "No image found with ID "+imageID, glanceErrorMessage(t, memberBody))
	require.Equal(t, http.StatusOK, showStatus, "%s", shown)
	require.Equal(t, http.StatusOK, listStatus, "%s", listed)
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	require.Equal(t, http.StatusOK, publicStatus, "%s", published)
	assert.Contains(t, string(listed), imageID)
	var renamed, public struct {
		Name       string `json:"name"`
		Owner      string `json:"owner"`
		Visibility string `json:"visibility"`
	}
	require.NoError(t, json.Unmarshal(updated, &renamed))
	require.NoError(t, json.Unmarshal(published, &public))
	assert.Equal(t, "renamed", renamed.Name)
	assert.Equal(t, tokenProjectID(t, owner), renamed.Owner)
	assert.Equal(t, "public", public.Visibility)
	assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
	assert.Equal(t, http.StatusNotFound, missingStatus)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L176-L196
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/discovery.py
func TestImageServiceRoleWithoutReaderWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	service := imagePolicyToken(t, instance, tokenProjectID(t, owner), "service")
	imageID := createPolicyImage(t, instance, owner.Token(), `{"name":"hidden"}`)

	showStatus, shown := imagePolicySend(t, instance, http.MethodGet, imagesPath+"/"+imageID, "", service, nil)
	listStatus, listed := imagePolicySend(t, instance, http.MethodGet, imagesPath, "", service, nil)
	detailStatus, detail := imagePolicySend(t, instance, http.MethodGet, imagePath+"/v2/info/import/detail", "",
		service, nil)

	assert.Equal(t, http.StatusNotFound, showStatus)
	assert.Equal(t, "The resource could not be found.", glanceErrorMessage(t, shown))
	assert.Equal(t, http.StatusForbidden, listStatus)
	assert.Equal(t, "You are not authorized to complete get_images action.", glanceErrorMessage(t, listed))
	require.Equal(t, http.StatusOK, detailStatus, "%s", detail)
	assert.JSONEq(t, `{
		"import-methods": {"description": "Import methods available.", "type": "array", "value": ["glance-direct"]},
		"plugins": []
	}`, string(detail))
}
