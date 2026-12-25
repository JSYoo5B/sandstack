package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageDocumentLimitsAndChoices(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	patch := map[string]string{
		"X-Auth-Token": auth["X-Auth-Token"],
		"Content-Type": "application/openstack-images-v2.1-json-patch",
	}
	half := strings.Repeat("v", 40<<10)
	large := half + half
	const id = "11111111-2222-4333-8444-555555555555"

	status, _, body := request(t, instance, http.MethodPost, imagesPath,
		`{"id":"`+id+`","note":"`+half+`","other":"`+half+`"}`, auth)
	require.Equal(t, http.StatusCreated, status, string(body))

	status, _, _ = request(t, instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"replace","path":"/note","value":"`+half+`"},{"op":"replace","path":"/other","value":"`+half+`"}]`, patch)
	assert.Equal(t, http.StatusOK, status)

	status, _, body = request(t, instance, http.MethodPost, metadefNamespacesPath,
		`{"namespace":"Large","description":"short","ignored":"`+large+`"}`, auth)
	assert.NotEqual(t, http.StatusRequestEntityTooLarge, status, string(body))

	status, _, body = request(t, instance, http.MethodPost, metadefNamespacesPath,
		`{"namespace":5,"visibility":"wide"}`, auth)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "'wide' is not one of")

	status, _, body = request(t, instance, http.MethodPut, imagesPath+"/"+id+"/file", "data",
		map[string]string{"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusBadRequest, status, string(body))
	status, _, body = request(t, instance, http.MethodPatch, imagesPath+"/"+id,
		`[{"op":"add","path":"/disk_format","value":"raw"},`+
			`{"op":"add","path":"/container_format","value":"bare"}]`, patch)
	require.Equal(t, http.StatusOK, status, string(body))
	status, _, body = request(t, instance, http.MethodPut, imagesPath+"/"+id+"/file", "data",
		map[string]string{"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, string(body))

	const sum = "8d777f385d3dfec8815d20f7496026dc"
	for query, matches := range map[string]bool{
		"checksum=" + sum + "&checksum=" + sum:              true,
		"checksum=" + sum + "&checksum=x&checksum=" + sum:   true,
		"checksum=x&checksum=" + sum:                        false,
		"checksum=" + sum + "&checksum=x":                   false,
		"os_hash_value=x&os_hash_value=" + sum + "&limit=5": false,
	} {
		status, _, body = request(t, instance, http.MethodGet, imagesPath+"?"+query, "", auth)
		assert.Equal(t, http.StatusOK, status, query)
		assert.Equal(t, matches, strings.Contains(string(body), id), query)
	}
}
