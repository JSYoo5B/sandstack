package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// All four mutations authorize before idempotence, tag limits and tag lookup.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/network.py#L398-L443
func TestTagWriteOwnedReaderAndServiceDeniedWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	service := newTagCreateRoleClient(t, f.instance, f.ownerProject, "service")
	path := networksPath + "/" + f.networkID
	tagsPath := path + "/tags"
	f.send(t, http.MethodPut, tagsPath, `{"tags":["existing"]}`, f.owner, http.StatusOK)
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	tags := f.send(t, http.MethodGet, tagsPath, "", f.owner, http.StatusOK)
	for _, caller := range []struct{ name, token string }{{"reader", reader.TokenID}, {"service", service.TokenID}} {
		t.Run(caller.name, func(t *testing.T) {
			auth := map[string]string{"X-Auth-Token": caller.token}
			for _, test := range []struct{ name, method, suffix, payload, action string }{
				{"replace unchanged", http.MethodPut, "", `{"tags":["existing"]}`, "update"},
				{"replace empty", http.MethodPut, "", `{"tags":[]}`, "update"},
				{"add existing", http.MethodPut, "/existing", "", "update"},
				{"add new", http.MethodPut, "/new", "", "update"},
				{"clear", http.MethodDelete, "", "", "delete"},
				{"remove existing", http.MethodDelete, "/existing", "", "delete"},
				{"remove missing", http.MethodDelete, "/missing", "", "delete"},
			} {
				t.Run(test.name, func(t *testing.T) {
					body := f.send(t, test.method, tagsPath+test.suffix, test.payload, auth, http.StatusForbidden)

					tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:"+test.action+"_network:tags is disallowed by policy")
					assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
					assert.JSONEq(t, string(tags), string(f.send(t, http.MethodGet, tagsPath, "", f.owner, http.StatusOK)))
				})
			}
		})
	}
	readerAuth := map[string]string{"X-Auth-Token": reader.TokenID}
	body := f.send(t, http.MethodPut, tagsPath, tagCreateRoleWireBatch(t, 51), readerAuth, http.StatusForbidden)
	tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:update_network:tags is disallowed by policy")
	body = f.send(t, http.MethodPut, tagsPath, tagCreateRoleWireBatch(t, 51), f.owner, http.StatusBadRequest)
	tagCreateRoleWireError(t, body, "BadRequest", "Bad networks request: The number of tags exceed the per-resource limit of 50.")
	body = f.send(t, http.MethodDelete, tagsPath+"/missing", "", f.owner, http.StatusNotFound)
	tagCreateRoleWireError(t, body, "TagNotFound", "Tag missing could not be found.")
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}

func TestTagWriteEmptyClearStillRequiresMemberWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	path := networksPath + "/" + f.networkID
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)

	body := f.send(t, http.MethodDelete, path+"/tags", "", map[string]string{"X-Auth-Token": reader.TokenID}, http.StatusForbidden)

	tagCreateRoleWireError(t, body, "PolicyNotAuthorized", "rule:delete_network:tags is disallowed by policy")
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
	assert.JSONEq(t, `{"tags":[]}`, string(f.send(t, http.MethodGet, path+"/tags", "", f.owner, http.StatusOK)))
}

// Replace-body and single-path validation precede elevated parent lookup;
// unknown parent metadata fails before the role check on every mutation.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L144-L204
func TestTagWriteValidationAndParentBeforeReaderPolicyWire(t *testing.T) {
	f := newPortMACWireFixture(t)
	reader := newTagCreateRoleClient(t, f.instance, f.ownerProject, "reader")
	auth := map[string]string{"X-Auth-Token": reader.TokenID}
	path := networksPath + "/" + f.networkID
	baseline := f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)
	longTag := strings.Repeat("x", 256)
	for _, id := range []string{f.networkID, unknownTagResourceID} {
		tagsPath := networksPath + "/" + id + "/tags"
		for _, test := range []struct{ payload, message string }{
			{`{}`, "Invalid tags body"},
			{`{"tags":null}`, "'None' is not a list"},
			{`{"tags":["duplicate","duplicate"]}`, "Duplicate items in the list: 'duplicate'"},
			{fmt.Sprintf(`{"tags":[%q]}`, longTag), "'" + longTag + "' exceeds maximum length of 255"},
		} {
			body := f.send(t, http.MethodPut, tagsPath, test.payload, auth, http.StatusBadRequest)
			tagCreateRoleWireError(t, body, "InvalidInput", "Invalid input for operation: "+test.message+".")
		}
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			body := f.send(t, method, tagsPath+"/"+longTag, "", auth, http.StatusBadRequest)
			tagCreateRoleWireError(t, body, "InvalidInput", "Invalid input for operation: '"+longTag+"' exceeds maximum length of 255.")
		}
	}
	for _, test := range []struct{ method, suffix, payload string }{
		{http.MethodPut, "", `{"tags":["new"]}`},
		{http.MethodPut, "/new", ""},
		{http.MethodDelete, "", ""},
		{http.MethodDelete, "/missing", ""},
	} {
		body := f.send(t, test.method, networksPath+"/"+unknownTagResourceID+"/tags"+test.suffix,
			test.payload, auth, http.StatusInternalServerError)
		tagCreateRoleWireError(t, body, "HTTPInternalServerError", "Request Failed: internal server error while processing your request.")
	}
	assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK)))
}
