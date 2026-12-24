package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/policy.py#L57-L79
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/policies/image.py
// https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L1121-L1147
func TestImageTokensWithoutProjectFailScopeChecksWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	private := createPolicyImage(t, instance, owner.Token(), `{"name":"private","visibility":"private"}`)
	community := createPolicyImage(t, instance, owner.Token(), `{"name":"community","visibility":"community"}`)
	tokens := map[string]string{
		"system admin": issueAdminToken(t, instance, `{"scope":"system"}`).ID,
		"domain reader": grantedScopeToken(t, instance, "image-domain-reader", "/domains/default", readerRoleID,
			`{"domain":{"id":"default"}}`),
	}
	concealed := "The resource could not be found."

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		admin, reader            string
	}{
		{"list", http.MethodGet, imagesPath, "", 403, refusedImageRule("get_images"), refusedImageRule("get_images")},
		{"create", http.MethodPost, imagesPath, `{"name":"scoped"}`, 403,
			refusedImageRule("add_image"), refusedImageRule("add_image")},
		{"private image", http.MethodGet, imagesPath + "/" + private, "", 404,
			concealed, "No image found with ID " + private},
		{"community image", http.MethodGet, imagesPath + "/" + community, "", 404, concealed, concealed},
		{"delete", http.MethodDelete, imagesPath + "/" + community, "", 404, concealed, concealed},
		{"schema without a rule", http.MethodGet, imagePath + "/v2/schemas/image", "", 200, "", ""},
		{"import info without a rule", http.MethodGet, imagePath + "/v2/info/import", "", 200, "", ""},
	} {
		for scope, token := range tokens {
			t.Run(test.name+" "+scope, func(t *testing.T) {
				status, headers, body := request(t, instance, test.method, test.path, test.body,
					map[string]string{"X-Auth-Token": token})

				assert.Equal(t, test.status, status, "%s", body)
				assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
				want := test.reader
				if scope == "system admin" {
					want = test.admin
				}
				assert.Contains(t, string(body), want)
			})
		}
	}
}

func refusedImageRule(rule string) string {
	return "You are not authorized to complete " + rule + " action."
}
