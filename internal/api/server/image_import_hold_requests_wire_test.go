package server_test

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	imageImportBody = `{"method":{"name":"glance-direct"}}`
	imagePatchV21   = "application/openstack-images-v2.1-json-patch"
)

// holdImageImport stages and imports an image that keeps importing.
func holdImageImport(t *testing.T, send func(method, path, contentType, body string) (int, []byte)) string {
	t.Helper()
	status, body := send(http.MethodPost, imagesPath, "",
		`{"disk_format":"raw","container_format":"bare","visibility":"shared"}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	path := imagesPath + "/" + created.ID
	status, body = send(http.MethodPut, path+"/stage", "application/octet-stream", "payload")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, body = send(http.MethodPost, path+"/import", "", imageImportBody)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return created.ID
}

// Requests on an importing image follow Glance's status setters and the
// checks that Nova and Cinder make on a source image.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/domain/__init__.py#L99-L270
func TestRequestsOnHeldImageImportWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner, other := authenticate(t, instance), authenticateSecond(t, instance)
	sender := func(token string) func(method, path, contentType, body string) (int, []byte) {
		return func(method, path, contentType, body string) (int, []byte) {
			headers := map[string]string{"X-Auth-Token": token}
			if contentType != "" {
				headers["Content-Type"] = contentType
			}
			status, _, data := request(t, instance, method, path, body, headers)
			return status, data
		}
	}
	send, member := sender(owner.Token()), sender(other.Token())
	admin := sender(issueAdminToken(t, instance, "").ID)
	control := func(method, path string) int {
		status, _, _ := request(t, instance, method, imageControls+path, "", adminHeaders)
		return status
	}
	require.Equal(t, http.StatusNoContent, control(http.MethodPut, "/hold-imports"))
	id := holdImageImport(t, send)
	path := imagesPath + "/" + id
	memberID := tokenProjectID(t, other)

	for _, step := range []struct {
		name                            string
		send                            func(method, path, contentType, body string) (int, []byte)
		method, path, contentType, body string
		status                          int
		want                            string
	}{
		{"deactivate", admin, http.MethodPost, path + "/actions/deactivate", "", "", 403,
			"Not allowed to deactivate image in status 'importing'"},
		{"reactivate", admin, http.MethodPost, path + "/actions/reactivate", "", "", 403,
			"Not allowed to reactivate image in status 'importing'"},
		{"take the lock", admin, http.MethodPatch, path, imagePatchV21,
			`[{"op":"remove","path":"/os_glance_import_task"}]`, 403,
			"Attribute 'os_glance_import_task' is reserved."},
		{"property", send, http.MethodPatch, path, imagePatchV21,
			`[{"op":"add","path":"/stage","value":"held"},{"op":"replace","path":"/disk_format","value":"iso"}]`,
			200, `"stage":"held"`},
		{"add a member", send, http.MethodPost, path + "/members", "", `{"member":"` + memberID + `"}`, 200, memberID},
		{"member image", member, http.MethodGet, path, "", "", 200, `"status":"importing"`},
		{"member tasks", member, http.MethodGet, path + "/tasks", "", "", 200, `{"tasks":[]}`},
		{"member import", member, http.MethodPost, path + "/import", "", imageImportBody, 409,
			"Image needs to be staged before 'glance-direct' method can be used"},
		{"member update", member, http.MethodPatch, path, imagePatchV21,
			`[{"op":"replace","path":"/name","value":"taken"}]`, 403, "You are not authorized to complete modify_image"},
		{"admin tasks", admin, http.MethodGet, path + "/tasks", "", "", 200, `"status":"processing"`},
		{"tasks", send, http.MethodGet, path + "/tasks", "", "", 200, `"status":"processing"`},
		{"boot", send, http.MethodPost, computePath + "/servers", "application/json",
			`{"server":{"name":"held","imageRef":"` + id + `","flavorRef":"1"}}`, 400, "Image " + id + " is not active."},
		{"volume", send, http.MethodPost, volumePath + "/" + tokenProjectID(t, owner) + "/volumes", "application/json",
			`{"volume":{"size":1,"imageRef":"` + id + `"}}`, 400, "Image " + id + " is not active."},
		{"proxy image", send, http.MethodGet, computePath + "/images/" + id, "", "", 200, `"status":"UNKNOWN"`},
		{"raw format", send, http.MethodPatch, path, imagePatchV21,
			`[{"op":"replace","path":"/disk_format","value":"raw"}]`, 200, `"disk_format":"raw"`},
		{"protect", send, http.MethodPatch, path, imagePatchV21,
			`[{"op":"replace","path":"/protected","value":true}]`, 200, `"protected":true`},
		{"delete a protected image", send, http.MethodDelete, path, "", "", 403,
			"Image " + id + " is protected and cannot be deleted."},
	} {
		status, body := step.send(step.method, step.path, step.contentType, step.body)

		assert.Equal(t, step.status, status, "%s: %s", step.name, body)
		assert.Contains(t, string(body), step.want, step.name)
	}
	require.Equal(t, http.StatusNoContent, control(http.MethodPut, "/images/"+id+"/complete-import"))
	status, body := send(http.MethodGet, path, "", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var finished map[string]any
	require.NoError(t, json.Unmarshal(body, &finished))

	assert.Equal(t, "active", finished["status"])
	assert.Equal(t, "held", finished["stage"])
	assert.Equal(t, true, finished["protected"])
	assert.EqualValues(t, 7, finished["virtual_size"])
	assert.NotContains(t, finished, "os_glance_import_task")
}

func TestRacingHeldImageImportControls(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	send := func(method, path, contentType, body string) (int, []byte) {
		headers := map[string]string{"X-Auth-Token": token}
		if contentType != "" {
			headers["Content-Type"] = contentType
		}
		status, _, data := request(t, instance, method, path, body, headers)
		return status, data
	}
	control := func(method, path string) int {
		status, _, _ := request(t, instance, method, path, "", adminHeaders)
		return status
	}
	require.Equal(t, http.StatusNoContent, control(http.MethodPut, imageControls+"/hold-imports"))
	for _, end := range []func(path string) int{
		func(path string) int {
			status, _ := send(http.MethodDelete, path, "", "")
			return status
		},
		func(string) int { return control(http.MethodPost, resetControlPath) },
	} {
		id := holdImageImport(t, send)
		path, controls := imagesPath+"/"+id, imageControls+"/images/"+id
		var completed, failed, updated, ended int
		var group sync.WaitGroup
		for _, act := range []func(){
			func() { completed = control(http.MethodPut, controls+"/complete-import") },
			func() { failed = control(http.MethodPut, controls+"/fail-import") },
			func() {
				updated, _ = send(http.MethodPatch, path, imagePatchV21, `[{"op":"add","path":"/k","value":"v"}]`)
			},
			func() { ended = end(path) },
		} {
			group.Add(1)
			go func() {
				defer group.Done()
				act()
			}()
		}
		group.Wait()

		assert.Equal(t, http.StatusNoContent, ended)
		assert.Contains(t, []int{http.StatusOK, http.StatusNotFound, http.StatusUnauthorized}, updated)
		assert.False(t, completed == http.StatusNoContent && failed == http.StatusNoContent)
		assert.Equal(t, http.StatusNotFound, control(http.MethodPut, controls+"/complete-import"))
	}
}
