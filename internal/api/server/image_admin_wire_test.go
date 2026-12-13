package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ownerUpdateRefusal = "403 Forbidden\n\nAccess was denied to this resource.\n\n" +
	" Owner can't be updated by non admin.  "

func replaceOwnerPatch(owner string) string {
	return `[{"op":"replace","path":"/owner","value":` + owner + `}]`
}

func imageOwnerOf(t *testing.T, data []byte) *string {
	t.Helper()
	var image struct {
		Owner *string `json:"owner"`
	}
	require.NoError(t, json.Unmarshal(data, &image), "%s", data)
	return image.Owner
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L792-L861
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L2169-L2173
func TestImageAdminReplacesOwnerWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	secondProject := tokenProjectID(t, second)
	admin := issueAdminToken(t, instance, "").ID
	patch := map[string]string{"Content-Type": imagePatchMedia}
	imageID := createPolicyImage(t, instance, owner.Token(), `{"name":"transfer","visibility":"private"}`)
	imageURL := imagesPath + "/" + imageID

	status, replaced := imagePolicySend(t, instance, http.MethodPatch, imageURL,
		replaceOwnerPatch(`"`+secondProject+`"`), admin, patch)
	require.Equal(t, http.StatusOK, status, "%s", replaced)
	formerStatus, former := imagePolicySend(t, instance, http.MethodGet, imageURL, "", owner.Token(), nil)
	newStatus, shown := imagePolicySend(t, instance, http.MethodGet, imageURL, "", second.Token(), nil)
	renameStatus, renamed := imagePolicySend(t, instance, http.MethodPatch, imageURL,
		`[{"op":"replace","path":"/name","value":"renamed"}]`, second.Token(), patch)
	clearStatus, cleared := imagePolicySend(t, instance, http.MethodPatch, imageURL, replaceOwnerPatch("null"),
		admin, patch)
	ownerlessStatus, ownerless := imagePolicySend(t, instance, http.MethodGet, imageURL, "", second.Token(), nil)

	assert.Equal(t, &secondProject, imageOwnerOf(t, replaced))
	assert.Equal(t, http.StatusNotFound, formerStatus)
	assert.Equal(t, "No image found with ID "+imageID, glanceErrorMessage(t, former))
	require.Equal(t, http.StatusOK, newStatus, "%s", shown)
	assert.JSONEq(t, string(replaced), string(shown))
	assert.Equal(t, http.StatusOK, renameStatus, "%s", renamed)
	require.Equal(t, http.StatusOK, clearStatus, "%s", cleared)
	assert.Contains(t, string(cleared), `"owner":null`)
	assert.Nil(t, imageOwnerOf(t, cleared))
	assert.Equal(t, http.StatusNotFound, ownerlessStatus)
	assert.Equal(t, "The resource could not be found.", glanceErrorMessage(t, ownerless))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L850-L852
func TestImageNonAdminOwnerReplacementRefusedWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	reader := imagePolicyToken(t, instance, tokenProjectID(t, second), "reader")
	admin := issueAdminToken(t, instance, "").ID
	patch := map[string]string{"Content-Type": imagePatchMedia}
	private := createPolicyImage(t, instance, owner.Token(), `{"name":"private","visibility":"private"}`)
	public := createPolicyImage(t, instance, admin, `{"name":"public","visibility":"public"}`)
	status, baseline := imagePolicySend(t, instance, http.MethodGet, imagesPath+"/"+private, "", owner.Token(), nil)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	change := replaceOwnerPatch(`"` + tokenProjectID(t, second) + `"`)

	ownerStatus, ownerBody := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+private, change,
		owner.Token(), patch)
	jsonStatus, jsonBody := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+private, change,
		owner.Token(), map[string]string{"Content-Type": imagePatchMedia, "Accept": "application/json"})
	readerStatus, readerBody := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+public, change,
		reader, patch)
	hiddenStatus, hiddenBody := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+private, change,
		second.Token(), patch)
	invalidStatus, invalidBody := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+private,
		replaceOwnerPatch("7"), owner.Token(), patch)
	_, current := imagePolicySend(t, instance, http.MethodGet, imagesPath+"/"+private, "", owner.Token(), nil)

	assert.Equal(t, http.StatusForbidden, ownerStatus)
	assert.Equal(t, ownerUpdateRefusal, string(ownerBody))
	assert.Equal(t, http.StatusForbidden, jsonStatus)
	assert.JSONEq(t, `{
		"message": "Access was denied to this resource.<br /><br />\nOwner can't be updated by non admin.\n\n",
		"code": "403 Forbidden",
		"title": "Forbidden"
	}`, string(jsonBody))
	assert.Equal(t, http.StatusForbidden, readerStatus)
	assert.Equal(t, ownerUpdateRefusal, string(readerBody))
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, "No image found with ID "+private, glanceErrorMessage(t, hiddenBody))
	assert.Equal(t, http.StatusBadRequest, invalidStatus, "%s", invalidBody)
	assert.JSONEq(t, string(baseline), string(current))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py#L101-L344
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/utils.py#L44-L73
func TestImageMembersSurviveOwnerReplacementWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	secondProject := tokenProjectID(t, second)
	admin := issueAdminToken(t, instance, "").ID
	imageID := createPolicyImage(t, instance, owner.Token(), `{"name":"shared","visibility":"shared"}`)
	membersURL := imagesPath + "/" + imageID + "/members"
	status, added := imagePolicySend(t, instance, http.MethodPost, membersURL, `{"member":"consumer"}`,
		owner.Token(), nil)
	require.Equal(t, http.StatusOK, status, "%s", added)
	status, baseline := imagePolicySend(t, instance, http.MethodGet, membersURL, "", owner.Token(), nil)
	require.Equal(t, http.StatusOK, status, "%s", baseline)

	status, replaced := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+imageID,
		replaceOwnerPatch(`"`+secondProject+`"`), admin, map[string]string{"Content-Type": imagePatchMedia})
	require.Equal(t, http.StatusOK, status, "%s", replaced)
	listStatus, listed := imagePolicySend(t, instance, http.MethodGet, membersURL, "", second.Token(), nil)
	addStatus, added := imagePolicySend(t, instance, http.MethodPost, membersURL, `{"member":"another"}`,
		second.Token(), nil)
	formerStatus, former := imagePolicySend(t, instance, http.MethodGet, membersURL, "", owner.Token(), nil)

	require.Equal(t, http.StatusOK, listStatus, "%s", listed)
	assert.JSONEq(t, string(baseline), string(listed))
	assert.Equal(t, http.StatusOK, addStatus, "%s", added)
	assert.Equal(t, http.StatusNotFound, formerStatus, "%s", former)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L226-L244
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L246-L264
func TestImageCreateWithOwnerWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	secondProject := tokenProjectID(t, authenticateSecond(t, instance))
	admin := issueAdminToken(t, instance, "").ID
	foreign := `{"name":"foreign","owner":"` + secondProject + `"}`

	adminStatus, created := imagePolicySend(t, instance, http.MethodPost, imagesPath, foreign, admin, nil)
	nullStatus, ownerless := imagePolicySend(t, instance, http.MethodPost, imagesPath,
		`{"name":"ownerless","owner":null}`, admin, nil)
	ownStatus, own := imagePolicySend(t, instance, http.MethodPost, imagesPath,
		`{"name":"own","owner":"`+tokenProjectID(t, owner)+`"}`, owner.Token(), nil)
	foreignStatus, refused := imagePolicySend(t, instance, http.MethodPost, imagesPath, foreign, owner.Token(),
		map[string]string{"Accept": "application/json"})
	memberNullStatus, memberNull := imagePolicySend(t, instance, http.MethodPost, imagesPath,
		`{"name":"ownerless","owner":null}`, owner.Token(), nil)

	require.Equal(t, http.StatusCreated, adminStatus, "%s", created)
	assert.Equal(t, &secondProject, imageOwnerOf(t, created))
	require.Equal(t, http.StatusCreated, nullStatus, "%s", ownerless)
	assert.Nil(t, imageOwnerOf(t, ownerless))
	require.Equal(t, http.StatusCreated, ownStatus, "%s", own)
	assert.Equal(t, http.StatusForbidden, foreignStatus)
	assert.JSONEq(t, `{
		"message": "Access was denied to this resource.<br /><br />\nYou are not permitted to create images owned by '`+
		secondProject+`'\n\n",
		"code": "403 Forbidden",
		"title": "Forbidden"
	}`, string(refused))
	assert.Equal(t, http.StatusForbidden, memberNullStatus)
	assert.Equal(t, "403 Forbidden\n\nAccess was denied to this resource.\n\n"+
		" You are not permitted to create images owned by 'None'  ", string(memberNull))
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L775-L790
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1968-L1983
func TestImageAdminReadsTasksOfAnotherProjectWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	ownerAuth := map[string]string{"X-Auth-Token": owner.Token()}
	imageID := createPolicyImage(t, instance, owner.Token(),
		`{"name":"tasks","visibility":"private","disk_format":"qcow2","container_format":"bare"}`)
	status, _, data := request(t, instance, http.MethodPut, imagesPath+"/"+imageID+"/stage", qcow2Text(""),
		map[string]string{"X-Auth-Token": owner.Token(), "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, _, data = request(t, instance, http.MethodPost, imagesPath+"/"+imageID+"/import",
		`{"method":{"name":"glance-direct"}}`, ownerAuth)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	tasksURL := imagesPath + "/" + imageID + "/tasks"
	status, own := imagePolicySend(t, instance, http.MethodGet, tasksURL, "", owner.Token(), nil)
	require.Equal(t, http.StatusOK, status, "%s", own)
	admin := imagePolicyToken(t, instance, tokenProjectID(t, authenticateSecond(t, instance)), "admin")

	adminStatus, listed := imagePolicySend(t, instance, http.MethodGet, tasksURL, "", admin, nil)

	require.Equal(t, http.StatusOK, adminStatus, "%s", listed)
	assert.JSONEq(t, string(own), string(listed))
	assert.Contains(t, string(listed), `"owner":"`+tokenProjectID(t, owner)+`"`)
}
