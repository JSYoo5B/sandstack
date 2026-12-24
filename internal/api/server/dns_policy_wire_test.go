package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dnsAcceptBody = `{"key":"{key}","zone_transfer_request_id":"{id}"}`

// Designate answers 404 for a zone that the caller's project cannot reach, and
// 403 for one that it can. Its middleware drops the domain of a token, so a
// domain administrator passes the policies but has no project.
//
// https://github.com/openstack/designate/tree/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/common/policies
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py
func TestDNSDefaultPolicyWire(t *testing.T) {
	w := newDNSWire(t)
	_, projectID := primaryComputeToken(t, w.instance)
	tokens := issuePolicyTokens(t, w.instance, projectID)
	admin := w
	admin.token = tokens.byCaller["admin"]
	admin.send(http.MethodPatch, "/quotas/"+projectID, `{"zones":1000}`, http.StatusOK)
	names := 0
	zone := func() string {
		names++
		return w.createZone("fresh" + string(rune('a'+names/26)) + string(rune('a'+names%26)) + ".example.")
	}
	created := func(path, body string, want int, headers ...string) string {
		resource, _ := w.send(http.MethodPost, path, body, want, headers...)
		return resource["id"].(string)
	}
	recordSets := 0
	recordSet := func(zonePath string) string {
		recordSets++
		return created(zonePath+"/recordsets", `{"name":"r`+string(rune('a'+recordSets))+
			`.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted)
	}
	offer := func() []string {
		request, _ := w.send(http.MethodPost, "/zones/"+zone()+"/tasks/transfer_requests", `{}`, http.StatusCreated)
		return []string{"{id}", request["id"].(string), "{key}", request["key"].(string)}
	}
	accept := func() string {
		request := offer()
		return created("/zones/tasks/transfer_accepts",
			`{"key":"`+request[3]+`","zone_transfer_request_id":"`+request[1]+`"}`, http.StatusCreated)
	}
	export := func() string { return created("/zones/"+zone()+"/tasks/export", "", http.StatusAccepted) }
	imported := func() string {
		return created(dnsImports, "not a zone file", http.StatusAccepted, "Content-Type", "text/dns")
	}
	fresh := func(create func() string) func() []string {
		return func() []string { return []string{"{id}", create()} }
	}

	zonePath := "/zones/" + w.createZone("example.com.")
	setPath := zonePath + "/recordsets/" + recordSet(zonePath)
	share := func(id string) string {
		return created("/zones/"+id+"/shares", `{"target_project_id":"`+tokens.otherProjectID+`"}`, http.StatusCreated)
	}
	freshShare := func() []string {
		id := zone()
		return []string{"{zone}", id, "{id}", share(id)}
	}
	exportPath, importPath := dnsExports+"/"+export(), dnsImports+"/"+imported()
	acceptPath := "/zones/tasks/transfer_accepts/" + accept()
	requestPath := "/zones/tasks/transfer_requests/" + offer()[1]
	var (
		//                      reader member manager admin service otherAdmin other domain system unscoped
		list     = policyAnswers{0, 0, 0, 0, 403, 0, 0, 0, 403, 403}
		create   = policyAnswers{403, 0, 0, 0, 403, 0, 0, 401, 403, 403}
		read     = policyAnswers{0, 0, 0, 0, 403, 404, 404, 404, 404, 404}
		write    = policyAnswers{403, 0, 0, 0, 403, 404, 404, 404, 404, 404}
		zoneTask = policyAnswers{403, 403, 403, 0, 403, 404, 404, 404, 404, 404}
		readTask = policyAnswers{0, 0, 0, 0, 403, 404, 404, 404, 403, 403}
		endTask  = policyAnswers{403, 0, 0, 0, 403, 404, 404, 404, 403, 403}
		admins   = policyAnswers{403, 403, 403, 0, 403, 0, 403, 0, 403, 403}
		anyone   = policyAnswers{}
	)
	const (
		get, post, put, patch = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch
		remove                = http.MethodDelete
		absent                = "00000000-0000-4000-8000-000000000000"
	)
	zoneFile := map[string]string{"Content-Type": "text/dns"}
	allProjects := map[string]string{"X-Auth-All-Projects": "true"}
	sudo := map[string]string{"X-Auth-Sudo-Project-ID": projectID}
	checkPolicyRoutes(t, w.instance, dnsPath, tokens, []policyRoute{
		{method: get, path: "/limits", served: 200, answers: anyone},
		{method: get, path: "/zones", served: 200, answers: list},
		{method: post, path: "/zones", served: 202, answers: create,
			body: `{"name":"z{n}.example.","email":"admin@example.com"}`},
		{method: get, path: zonePath, served: 200, answers: read},
		{method: patch, path: zonePath, served: 200, answers: write, body: `{"description":"x"}`},
		{method: remove, path: "/zones/{id}", served: 202, answers: write, fresh: fresh(zone)},
		{method: get, path: zonePath + "/nameservers", served: 200, answers: read},
		{method: post, path: "/zones/{id}/tasks/abandon", served: 204, answers: zoneTask, fresh: fresh(zone)},
		{method: post, path: zonePath + "/tasks/xfr", served: 400, answers: write},
		{method: post, path: zonePath + "/tasks/pool_move", served: 400, answers: zoneTask, body: `{}`},
		{method: get, path: zonePath, served: 200, answers: admins, headers: allProjects},
		{method: get, path: zonePath, served: 200, answers: admins, headers: sudo},
		{method: post, path: "/zones", served: 202, answers: admins, headers: sudo,
			body: `{"name":"z{n}.example.","email":"admin@example.com"}`},

		{method: get, path: "/recordsets", served: 200, answers: list},
		{method: get, path: zonePath + "/recordsets", served: 200, answers: read},
		{method: post, path: zonePath + "/recordsets", served: 202, answers: write,
			body: `{"name":"r{n}.example.com.","type":"A","records":["192.0.2.1"]}`},
		{method: get, path: setPath, served: 200, answers: read},
		{method: put, path: setPath, served: 202, answers: write, body: `{"records":["192.0.2.2"]}`},
		{method: remove, path: zonePath + "/recordsets/{id}", served: 202, answers: write,
			fresh: fresh(func() string { return recordSet(zonePath) })},

		{method: get, path: zonePath + "/shares", served: 200,
			answers: policyAnswers{403, 0, 0, 0, 403, 0, 0, 0, 403, 403}},
		{method: post, path: "/zones/{id}/shares", served: 201, answers: write, fresh: fresh(zone),
			body: `{"target_project_id":"` + tokens.otherProjectID + `"}`},
		// The project that receives a share sees it, but cannot open it.
		{method: get, path: "/zones/{zone}/shares/{id}", served: 200, fresh: freshShare,
			answers: policyAnswers{403, 0, 0, 0, 403, 404, 403, 404, 404, 404}},
		{method: remove, path: "/zones/{zone}/shares/{id}", served: 204, fresh: freshShare,
			answers: policyAnswers{403, 0, 0, 0, 403, 404, 403, 404, 404, 404}},

		// A transfer request without a target is open to every project's token.
		{method: post, path: "/zones/{id}/tasks/transfer_requests", served: 201, answers: write, body: `{}`,
			fresh: fresh(zone)},
		{method: get, path: "/zones/tasks/transfer_requests", served: 200, answers: anyone},
		{method: get, path: requestPath, served: 200, answers: policyAnswers{0, 0, 0, 0, 0, 0, 0, 0, 403, 0}},
		{method: patch, path: requestPath, served: 200, body: `{"description":"x"}`,
			answers: policyAnswers{403, 0, 0, 0, 403, 404, 403, 404, 403, 403}},
		{method: remove, path: "/zones/tasks/transfer_requests/{id}", served: 204, answers: write, fresh: offer},
		{method: get, path: "/zones/tasks/transfer_accepts", served: 200, answers: admins},
		{method: post, path: "/zones/tasks/transfer_accepts", served: 201, fresh: offer, body: dnsAcceptBody,
			answers: policyAnswers{0, 0, 0, 0, 0, 0, 0, 401, 403, 401}},
		{method: get, path: acceptPath, served: 200, answers: read},

		{method: get, path: dnsImports, served: 200, answers: list},
		{method: post, path: dnsImports, served: 202, answers: create, headers: zoneFile, body: "not a zone file"},
		{method: get, path: importPath, served: 200, answers: readTask},
		{method: remove, path: dnsImports + "/{id}", served: 204, answers: endTask, fresh: fresh(imported)},
		{method: post, path: zonePath + "/tasks/export", served: 202, answers: write},
		{method: get, path: dnsExports, served: 200, answers: list},
		{method: get, path: exportPath, served: 200, answers: readTask},
		{method: get, path: exportPath + "/export", served: 200, answers: endTask,
			headers: map[string]string{"Accept": "text/dns"}},
		{method: remove, path: dnsExports + "/{id}", served: 204, answers: endTask, fresh: fresh(export)},

		{method: get, path: dnsFloatingIPs, served: 200, answers: list},
		{method: get, path: dnsFloatingIPs + "/RegionOne:" + absent, served: 404, answers: list},
		{method: patch, path: dnsFloatingIPs + "/RegionOne:" + absent, served: 404, body: `{"ptrdname":null}`,
			answers: policyAnswers{403, 0, 0, 0, 403, 0, 0, 0, 403, 403}},

		{method: get, path: "/quotas", served: 200, answers: list},
		// An administrator of another project passes the policy, but Designate
		// asks for the all-projects option as well.
		{method: get, path: "/quotas/" + projectID, served: 200,
			answers: policyAnswers{0, 0, 0, 0, 403, 403, 403, 403, 403, 403}},
		{method: get, path: "/quotas/" + projectID, served: 200, answers: admins, headers: allProjects},
		{method: patch, path: "/quotas/" + projectID, served: 200, body: `{"zones":1000}`,
			answers: policyAnswers{403, 403, 403, 0, 403, 403, 403, 401, 401, 401}},
		{method: remove, path: "/quotas/" + tokens.otherProjectID, served: 204, answers: admins},

		{method: get, path: "/pools", served: 200, answers: admins},
		{method: get, path: "/pools/794ccc2c-d751-44fe-b57f-8894c9f5c842", served: 200, answers: admins},
		{method: get, path: "/tlds", served: 200, answers: admins},
		{method: get, path: "/tlds/" + absent, served: 404, answers: admins},
		{method: remove, path: "/tlds/" + absent, served: 404, answers: admins},
		{method: get, path: "/blacklists", served: 200, answers: admins},
		{method: post, path: "/blacklists", served: 201, answers: admins, body: `{"pattern":"^blocked{n}\\.$"}`},
		{method: get, path: "/blacklists/" + absent, served: 404, answers: admins},
		{method: remove, path: "/blacklists/" + absent, served: 404, answers: admins},
		{method: get, path: "/tsigkeys", served: 200, answers: admins},
		{method: post, path: "/tsigkeys", served: 201, answers: admins, body: `{"name":"k{n}","algorithm":` +
			`"hmac-sha256","secret":"c2VjcmV0","scope":"POOL","resource_id":"794ccc2c-d751-44fe-b57f-8894c9f5c842"}`},
		{method: get, path: "/tsigkeys/" + absent, served: 404, answers: admins},
		{method: remove, path: "/tsigkeys/" + absent, served: 404, answers: admins},
		// This comes last, since a zone then has to end in a known TLD.
		{method: post, path: "/tlds", served: 201, answers: admins, body: `{"name":"tld{n}"}`},
	})
}

func TestDNSOwnershipPolicyWire(t *testing.T) {
	w := newDNSWire(t)
	_, projectID := primaryComputeToken(t, w.instance)
	tokens := issuePolicyTokens(t, w.instance, projectID)
	zonePath := "/zones/" + w.createZone("example.com.")
	const address = `"type":"A","records":["192.0.2.1"]}`
	ownSet, _ := w.send(http.MethodPost, zonePath+"/recordsets", `{"name":"own.example.com.",`+address,
		http.StatusAccepted)
	w.shareZone(zonePath, tokens.otherProjectID)
	other := w
	other.token = tokens.byCaller["other"]
	otherSet, _ := other.send(http.MethodPost, zonePath+"/recordsets", `{"name":"other.example.com.",`+address,
		http.StatusAccepted)
	offered := "/zones/" + w.createZone("example.net.")
	request, _ := w.send(http.MethodPost, offered+"/tasks/transfer_requests",
		`{"target_project_id":"`+tokens.otherProjectID+`"}`, http.StatusCreated)
	requestPath := "/zones/tasks/transfer_requests/" + request["id"].(string)

	const get, post, put, patch, remove = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete
	//                      reader member manager admin service otherAdmin other domain system unscoped
	sharedRead := policyAnswers{0, 0, 0, 0, 403, 404, 0, 404, 404, 404}
	sharedWrite := policyAnswers{403, 0, 0, 0, 403, 404, 403, 404, 404, 404}
	sharedUse := policyAnswers{403, 0, 0, 0, 403, 404, 0, 404, 404, 404}
	checkPolicyRoutes(t, w.instance, dnsPath, tokens, []policyRoute{
		{method: get, path: zonePath, served: 200, answers: sharedRead},
		{method: patch, path: zonePath, served: 200, answers: sharedWrite, body: `{"description":"x"}`},
		{method: get, path: zonePath + "/nameservers", served: 200,
			answers: policyAnswers{0, 0, 0, 0, 403, 404, 403, 404, 404, 404}},
		{method: get, path: zonePath + "/recordsets", served: 200, answers: sharedRead},
		{method: post, path: zonePath + "/recordsets", served: 202, answers: sharedUse,
			body: `{"name":"r{n}.example.com.",` + address},
		{method: put, path: zonePath + "/recordsets/" + ownSet["id"].(string), served: 202, answers: sharedWrite,
			body: `{"records":["192.0.2.2"]}`},
		{method: put, path: zonePath + "/recordsets/" + otherSet["id"].(string), served: 202, answers: sharedUse,
			body: `{"records":["192.0.2.2"]}`},
		{method: post, path: zonePath + "/tasks/transfer_requests", served: 201, answers: policyAnswers{
			403, 0, 409, 409, 403, 404, 403, 404, 404, 404}, body: `{}`},
		{method: remove, path: zonePath, served: 400, answers: sharedWrite},

		// A target limits the request to that project and to administrators.
		{method: get, path: requestPath, served: 200,
			answers: policyAnswers{403, 0, 0, 0, 403, 0, 0, 0, 403, 403}},
		{method: remove, path: requestPath, served: 204,
			answers: policyAnswers{403, 0, 404, 404, 404, 404, 404, 404, 404, 404}},
	})
}

func TestDNSDomainMemberHasNoProjectWire(t *testing.T) {
	w := newDNSWire(t)
	w.createZone("example.com.")
	domainMember := w
	domainMember.token = issueDomainRoleToken(t, w.instance, "dns-domain-member", memberRoleID)

	listed, _ := domainMember.send(http.MethodGet, "/zones", "", http.StatusOK)
	refused, _ := domainMember.send(http.MethodPost, "/zones",
		`{"name":"example.net.","email":"admin@example.com"}`, http.StatusUnauthorized)

	assert.Empty(t, listed["zones"])
	assert.Equal(t, "missing_project_id", refused["type"])
}

func TestDNSTransferNeedsAProjectWire(t *testing.T) {
	w := newDNSWire(t)
	zonePath := "/zones/" + w.createZone("example.com.")
	offer, _ := w.send(http.MethodPost, zonePath+"/tasks/transfer_requests", `{}`, http.StatusCreated)
	unscoped, _ := newUnscopedIdentityClient(t, w.instance.URL+identityPath)
	stranger := w
	stranger.token = unscoped.Token()

	refused, _ := stranger.send(http.MethodPost, "/zones/tasks/transfer_accepts",
		`{"key":"`+offer["key"].(string)+`","zone_transfer_request_id":"`+offer["id"].(string)+`"}`,
		http.StatusUnauthorized)
	kept, _ := w.send(http.MethodGet, zonePath, "", http.StatusOK)

	require.Equal(t, "missing_project_id", refused["type"])
	assert.NotEmpty(t, kept["project_id"])
}
