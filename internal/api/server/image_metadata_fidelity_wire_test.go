package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L863-L884
func TestImageNonAdminOwnerAddRefusedWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	secondProject := tokenProjectID(t, authenticateSecond(t, instance))
	image := imagesPath + "/" + createPolicyImage(t, instance, owner.Token(), `{"name":"owned"}`)
	current := `[{"op":"add","path":"/owner","value":"` + secondProject + `"}]`
	legacy := `[{"add":"/owner","value":"` + secondProject + `"}]`
	legacyHeaders := map[string]string{"Content-Type": "application/openstack-images-v2.0-json-patch"}
	headers := map[string]string{"Content-Type": imagePatchMedia}

	currentStatus, currentBody := imagePolicySend(t, instance, http.MethodPatch, image, current, owner.Token(), headers)
	legacyStatus, legacyBody := imagePolicySend(t, instance, http.MethodPatch, image, legacy, owner.Token(), legacyHeaders)
	presentStatus, present := imagePolicySend(t, instance, http.MethodPatch, image, legacy, admin, legacyHeaders)
	adminStatus, changed := imagePolicySend(t, instance, http.MethodPatch, image, current, admin, headers)

	assert.Equal(t, http.StatusForbidden, currentStatus)
	assert.Equal(t, ownerUpdateRefusal, string(currentBody))
	assert.Equal(t, http.StatusForbidden, legacyStatus)
	assert.Equal(t, ownerUpdateRefusal, string(legacyBody))
	assert.Equal(t, http.StatusConflict, presentStatus)
	assert.Contains(t, string(present), "Property owner already present.")
	require.Equal(t, http.StatusOK, adminStatus, "%s", changed)
	assert.Equal(t, &secondProject, imageOwnerOf(t, changed))
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L1027-L1032
func TestImageUnchangedPatchRefreshesUpdatedAt(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: "same"}).Extract()
	require.NoError(t, err)

	waitForImageSecond(t)
	status, body := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+created.ID, `[]`,
		provider.Token(), map[string]string{"Content-Type": imagePatchMedia})
	require.Equal(t, http.StatusOK, status, "%s", body)
	empty, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	repeated, err := images.Update(t.Context(), client, created.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: "same"},
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, created.UpdatedAt, empty.UpdatedAt)
	assert.True(t, repeated.UpdatedAt.After(created.UpdatedAt))
	assert.Equal(t, created.CreatedAt, repeated.CreatedAt)
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L108-L122
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L705-L743
func TestImageStoredValueLimitsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	headers := map[string]string{"Content-Type": imagePatchMedia}
	image := imagesPath + "/" + createPolicyImage(t, instance, token, `{"name":"limits","tags":["kept"]}`)

	for _, test := range []struct{ field, value, message string }{
		{"min_disk", "2147483648", "'min_disk' value out of range, must not exceed 2147483647."},
		{"min_ram", "9223372036854775808", "'min_ram' value out of range, must not exceed 2147483647."},
		{"name", `"disk 💾"`, "Name can't contain 4 byte unicode characters."},
		{"os_distro", `"🐧"`, "Os_Distro can't contain 4 byte unicode characters."},
		{"🐧", `"linux"`, "Property names can't contain 4 byte unicode."},
		{"tags", `["🐧"]`, "Param values can't contain 4 byte unicode."},
	} {
		status, body := imagePolicySend(t, instance, http.MethodPost, imagesPath,
			`{"`+test.field+`":`+test.value+`}`, token, nil)
		assert.Equal(t, http.StatusBadRequest, status, "create %s: %s", test.field, body)
		assert.Equal(t, test.message, glanceErrorMessage(t, body))

		status, body = imagePolicySend(t, instance, http.MethodPatch, image,
			`[{"op":"add","path":"/`+test.field+`","value":`+test.value+`}]`, token, headers)
		assert.Equal(t, http.StatusBadRequest, status, "update %s: %s", test.field, body)
		assert.Equal(t, test.message, glanceErrorMessage(t, body))
	}
	tagStatus, tagBody := imagePolicySend(t, instance, http.MethodPut, image+"/tags/"+url.PathEscape("🐧"), "",
		token, nil)
	largestStatus, largest := imagePolicySend(t, instance, http.MethodPatch, image,
		`[{"op":"replace","path":"/min_ram","value":2147483647},{"op":"add","path":"/note","value":"한글 é"}]`,
		token, headers)

	assert.Equal(t, http.StatusBadRequest, tagStatus)
	assert.Equal(t, "Could not update image: Param values can't contain 4 byte unicode.",
		glanceErrorMessage(t, tagBody))
	require.Equal(t, http.StatusOK, largestStatus, "%s", largest)
	assert.Contains(t, string(largest), `"tags":["kept"]`)
	assert.Contains(t, string(largest), `"name":"limits"`)
}

// Glance saves the image record before its tags, each in its own transaction.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/__init__.py#L162-L190
func TestImageRecordSurvivesRefusedTags(t *testing.T) {
	const id = "11111111-2222-4333-8444-55555555bbbb"
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	createStatus, _ := imagePolicySend(t, instance, http.MethodPost, imagesPath,
		`{"id":"`+id+`","name":"kept","tags":["ok","🐧"]}`, token, nil)
	updateStatus, _ := imagePolicySend(t, instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"replace","path":"/name","value":"renamed"},{"op":"replace","path":"/tags","value":["🐧"]}]`,
		token, map[string]string{"Content-Type": imagePatchMedia})
	status, body := imagePolicySend(t, instance, http.MethodGet, imagesPath+"/"+id, "", token, nil)

	assert.Equal(t, http.StatusBadRequest, createStatus)
	assert.Equal(t, http.StatusBadRequest, updateStatus)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"name":"renamed"`)
	assert.Contains(t, string(body), `"tags":[]`)
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L146-L244
func TestImageEncryptionPropertyChecksWire(t *testing.T) {
	const key = `"os_encrypt_key_id":"11111111-2222-4333-8444-55555555cccc"`
	const v1 = key + `,"os_encrypt_format":"LUKSv1"`
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, test := range []struct {
		body    string
		status  int
		message string
	}{
		{`{"visibility":"private","container_format":"luks","disk_format":"raw",` + v1 + `}`, 201, ""},
		{`{"visibility":"private","container_format":"bare","disk_format":"qcow2",` + v1 + `}`, 201, ""},
		{`{"container_format":"luks","disk_format":"raw",` + v1 + `}`, 400,
			"Encrypted images must be created with visibility set to private."},
		{`{"container_format":"luks","disk_format":"raw",` + key + `}`, 400,
			"Encrypted image with container_format 'luks' is missing mandatory encryption parameter 'os_encrypt_format'."},
		{`{"container_format":"luks","disk_format":"qcow2",` + v1 + `}`, 400,
			"Invalid container_format and disk_format combination for encrypted image: ('luks', 'qcow2'). " +
				"Must be one of: (bare, qcow2), (luks, raw), (luks, gpt)"},
		{`{"container_format":"bare","disk_format":"qcow2",` + key + `,"os_encrypt_format":"LUKSv2"}`, 400,
			"Invalid value for property 'os_encrypt_format'. Must be one of: LUKSv1"},
		{`{"cinder_encryption_key_id":"key"}`, 400,
			"Encrypted images must be created with visibility set to private."},
		{`{"cinder_encryption_key_id":"key","visibility":"private"}`, 201, ""},
	} {
		status, body := imagePolicySend(t, instance, http.MethodPost, imagesPath, test.body, token, nil)

		require.Equal(t, test.status, status, "%s: %s", test.body, body)
		if test.message != "" {
			assert.Equal(t, test.message, glanceErrorMessage(t, body))
		}
	}
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L746-L773
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L541-L554
func TestImageListFiltersReadISODatesWire(t *testing.T) {
	const name = "2026-12-01T10:00:00Z"
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := imageClients(t, provider)[0]
	created, err := images.Create(t.Context(), client, images.CreateOpts{Name: name}).Extract()
	require.NoError(t, err)

	pages, err := images.List(client, images.ListOpts{Name: name}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	for value, want := range map[string]int{
		"gte:2020-01-01":          1,
		"gt:2020-01-01T00:00:00":  1,
		"gt:2020-01-01 00:00":     1,
		"lt:20200101":             0,
		"2020-01-01T00:00:00":     0,
		"lt:2020-01-01T00:00:00Z": 0,
	} {
		for _, field := range []string{"created_at", "updated_at"} {
			query := url.Values{"name": {name}, field: {value}}
			status, body := imagePolicySend(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "",
				provider.Token(), nil)
			require.Equal(t, http.StatusOK, status, "%s: %s", value, body)
			var page struct {
				Images []json.RawMessage `json:"images"`
			}
			require.NoError(t, json.Unmarshal(body, &page))
			assert.Len(t, page.Images, want, "%s=%s", field, value)
		}
	}
	status, body := imagePolicySend(t, instance, http.MethodGet, imagesPath+"?name="+
		strings.Replace(name, "T", "t", 1), "", provider.Token(), nil)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "Unable to filter by unknown operator '2026-12-01t10'.")
}
