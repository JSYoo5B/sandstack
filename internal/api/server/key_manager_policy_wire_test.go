package server_test

import (
	"fmt"
	"net/http"
	"path"
	"testing"
)

// Barbican looks a secret or container up without its project, so another
// project gets 403. An order belongs to a project's list, so it gets 404. A
// token without a project gets 401.
//
// https://github.com/openstack/barbican/tree/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/policies
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/__init__.py#L97-L146
func TestKeyManagerDefaultPolicyWire(t *testing.T) {
	k := newKeyManagerWire(t)
	projectID := projectOf(t, k)
	tokens := issuePolicyTokens(t, k.instance, projectID)
	admin := k.as(tokens.byCaller["admin"])
	origin := k.instance.URL + keyManagerPath
	const (
		get, post, put, patch = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch
		remove                = http.MethodDelete
		generic               = `{"type":"generic"}`
		order                 = `{"type":"key","meta":{"algorithm":"aes","bit_length":256}}`
		secretConsumer        = `{"service":"image","resource_type":"images","resource_id":"{n}"}`
		secretUser            = `{"service":"image","resource_type":"images","resource_id":"user"}`
		containerConsumer     = `{"name":"c{n}","URL":"https://example.test/"}`
		containerUser         = `{"name":"user","URL":"https://example.test/"}`
		projectAccess         = `{"read":{"project-access":true}}`
		transportKey          = `{"plugin_name":"plugin.{n}","transport_key":"made-up key"}`
	)
	secret, container := k.create(t, "/secrets", textSecret), k.create(t, "/containers", generic)
	reference := func(id string) string { return fmt.Sprintf(`{"name":"key","secret_ref":%q}`, origin+id) }
	k.send(t, post, secret+"/metadata", `{"key":"kept","value":"v"}`, http.StatusCreated)
	fresh := func(collection, body string) func() []string {
		return func() []string { return []string{"{id}", path.Base(k.create(t, collection, body))} }
	}
	before := func(by keyManagerWire, method, path, body string, want int) func() []string {
		return func() []string {
			by.send(t, method, path, body, want)
			return nil
		}
	}
	filled := func() []string {
		created := k.create(t, "/containers", generic)
		k.send(t, post, created+"/secrets", reference(secret), http.StatusCreated)
		return []string{"{id}", path.Base(created)}
	}
	setQuotas := before(admin, put, "/project-quotas/"+projectID, `{"project_quotas":{"cas":-1}}`, http.StatusNoContent)

	var (
		//                      reader member manager admin service otherAdmin other domain system unscoped
		members  = policyAnswers{403, 0, 0, 0, 403, 0, 0, 401, 401, 401}
		readers  = policyAnswers{0, 0, 0, 0, 403, 0, 0, 401, 401, 401}
		admins   = policyAnswers{403, 403, 403, 0, 403, 0, 403, 401, 401, 401}
		describe = policyAnswers{403, 0, 0, 0, 403, 0, 403, 401, 401, 401}
		use      = policyAnswers{403, 0, 0, 0, 403, 403, 403, 401, 401, 401}
		useOrder = policyAnswers{403, 0, 0, 0, 403, 404, 404, 401, 401, 401}
	)
	plain := map[string]string{"Accept": "text/plain"}
	text := map[string]string{"Content-Type": "text/plain"}
	latest := map[string]string{"OpenStack-API-Version": "key-manager 1.3"}
	checkPolicyRoutes(t, k.instance, keyManagerPath, tokens, []policyRoute{
		{method: get, path: "/secrets", served: 200, answers: members},
		{method: post, path: "/secrets", served: 201, answers: members, body: textSecret},
		// The admin role of any project describes and deletes a secret, but only
		// that of its own project reads the payload.
		{method: get, path: secret, served: 200, answers: describe},
		{method: get, path: secret, served: 200, answers: use, headers: plain},
		{method: get, path: secret + "/payload", served: 200, answers: use},
		{method: put, path: "/secrets/{id}", served: 204, answers: use, headers: text, body: "made-up",
			fresh: fresh("/secrets", `{"name":"later"}`)},
		{method: remove, path: "/secrets/{id}", served: 204, answers: describe, fresh: fresh("/secrets", textSecret)},
		{method: put, path: secret + "/secret-store/" + unknownTransportKey, served: 400, answers: admins,
			headers: latest},

		{method: get, path: secret + "/metadata", served: 200, answers: use},
		{method: post, path: secret + "/metadata", served: 201, answers: use, body: `{"key":"k{n}","value":"v"}`},
		{method: put, path: secret + "/metadata", served: 201, answers: use, body: `{"metadata":{"kept":"v"}}`},
		{method: get, path: secret + "/metadata/kept", served: 200, answers: use},
		{method: put, path: secret + "/metadata/kept", served: 200, answers: use, body: `{"key":"kept","value":"w"}`},
		{method: remove, path: secret + "/metadata/kept", served: 204, answers: use,
			fresh: before(k, put, secret+"/metadata", `{"metadata":{"kept":"v"}}`, http.StatusCreated)},

		{method: get, path: secret + "/acl", served: 200, answers: use},
		{method: put, path: secret + "/acl", served: 200, answers: use, body: projectAccess},
		{method: patch, path: secret + "/acl", served: 200, answers: use, body: projectAccess},
		{method: remove, path: secret + "/acl", served: 200, answers: use},

		{method: get, path: secret + "/consumers", served: 200, answers: use},
		{method: post, path: secret + "/consumers", served: 200, answers: use, body: secretConsumer},
		{method: remove, path: secret + "/consumers", served: 200, answers: use, body: secretUser,
			fresh: before(k, post, secret+"/consumers", secretUser, http.StatusOK)},

		{method: get, path: "/containers", served: 200, answers: members},
		{method: post, path: "/containers", served: 201, answers: members, body: generic},
		{method: get, path: container, served: 200, answers: use},
		{method: remove, path: "/containers/{id}", served: 204, answers: use, fresh: fresh("/containers", generic)},
		{method: post, path: "/containers/{id}/secrets", served: 201, answers: use, body: reference(secret),
			fresh: fresh("/containers", generic)},
		{method: remove, path: "/containers/{id}/secrets", served: 204, answers: use, body: reference(secret),
			fresh: filled},
		{method: get, path: container + "/acl", served: 200, answers: use},
		{method: put, path: container + "/acl", served: 200, answers: use, body: projectAccess},
		{method: patch, path: container + "/acl", served: 200, answers: use, body: projectAccess},
		{method: remove, path: container + "/acl", served: 200, answers: use},
		{method: get, path: container + "/consumers", served: 200, answers: use},
		{method: post, path: container + "/consumers", served: 200, answers: use, body: containerConsumer},
		{method: remove, path: container + "/consumers", served: 200, answers: use, body: containerUser,
			fresh: before(k, post, container+"/consumers", containerUser, http.StatusOK)},

		{method: get, path: "/orders", served: 200, answers: members},
		{method: post, path: "/orders", served: 202, answers: members, body: order},
		{method: put, path: "/orders", served: 405, answers: members, body: `{}`},
		{method: get, path: "/orders/{id}", served: 200, answers: useOrder, fresh: fresh("/orders", order)},
		{method: remove, path: "/orders/{id}", served: 204, answers: useOrder, fresh: fresh("/orders", order)},

		{method: get, path: "/quotas", served: 200, answers: readers},
		{method: get, path: "/project-quotas", served: 200, answers: admins},
		{method: get, path: "/project-quotas/" + projectID, served: 200, answers: admins, fresh: setQuotas},
		{method: put, path: "/project-quotas/" + projectID, served: 204, answers: admins,
			body: `{"project_quotas":{"cas":-1}}`},
		{method: remove, path: "/project-quotas/" + projectID, served: 204, answers: admins, fresh: setQuotas},

		{method: get, path: "/transport_keys", served: 200, answers: readers},
		{method: post, path: "/transport_keys", served: 201, answers: admins, body: transportKey},
		{method: remove, path: "/transport_keys/" + unknownTransportKey, served: 404, answers: admins},
		{method: get, path: "/secret-stores", served: 404, answers: readers},
		{method: get, path: "/secret-stores/global-default", served: 404, answers: readers},
		{method: get, path: "/secret-stores/preferred", served: 404, answers: readers},
	})
}

// The caller that owns the resources is their creator, so the member and the
// manager of the table are other users of the same project.
func TestKeyManagerAccessListPolicyWire(t *testing.T) {
	k := newKeyManagerWire(t)
	tokens := issuePolicyTokens(t, k.instance, projectOf(t, k))
	secret, container := k.create(t, "/secrets", textSecret), k.create(t, "/containers", `{"type":"generic"}`)
	restricted := fmt.Sprintf(`{"read":{"users":[%q],"project-access":false}}`, tokens.otherUserID)
	for _, resource := range []string{secret, container} {
		k.send(t, http.MethodPut, resource+"/acl", restricted, http.StatusOK)
	}

	const get, post, put, remove = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete
	var (
		//                      reader member manager admin service otherAdmin other domain system unscoped
		describe = policyAnswers{403, 403, 403, 0, 403, 0, 0, 401, 401, 401}
		read     = policyAnswers{403, 403, 403, 0, 403, 403, 0, 401, 401, 401}
		change   = policyAnswers{403, 403, 403, 0, 403, 403, 403, 401, 401, 401}
	)
	checkPolicyRoutes(t, k.instance, keyManagerPath, tokens, []policyRoute{
		{method: get, path: secret, served: 200, answers: describe},
		{method: get, path: secret + "/payload", served: 200, answers: read},
		{method: get, path: secret + "/metadata", served: 200, answers: read},
		{method: put, path: secret + "/metadata", served: 201, answers: change, body: `{"metadata":{}}`},
		{method: get, path: secret + "/acl", served: 200, answers: change},
		{method: get, path: secret + "/consumers", served: 200, answers: read},
		{method: post, path: secret + "/consumers", served: 200, answers: read,
			body: `{"service":"image","resource_type":"images","resource_id":"{n}"}`},
		{method: get, path: container, served: 200, answers: read},
		{method: get, path: container + "/acl", served: 200, answers: change},
		{method: get, path: container + "/consumers", served: 200, answers: read},
		{method: post, path: container + "/consumers", served: 200, answers: read,
			body: `{"name":"c{n}","URL":"https://example.test/"}`},
		{method: post, path: container + "/secrets", served: 201, answers: change,
			body: fmt.Sprintf(`{"name":"key","secret_ref":%q}`, k.instance.URL+keyManagerPath+secret)},
	})
	k.send(t, get, secret+"/payload", "", http.StatusOK)
	k.send(t, get, container, "", http.StatusOK)
	checkPolicyRoutes(t, k.instance, keyManagerPath, tokens, []policyRoute{
		{method: remove, path: container, served: 204,
			answers: policyAnswers{403, 403, 403, 0, 404, 404, 404, 401, 401, 401}},
		{method: remove, path: secret, served: 204,
			answers: policyAnswers{403, 403, 403, 0, 404, 404, 404, 401, 401, 401}},
	})
}
