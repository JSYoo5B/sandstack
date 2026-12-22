package compute

import (
	"net/http"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

type flavorAccessEntry struct {
	FlavorID string `json:"flavor_id"`
	TenantID string `json:"tenant_id"`
}

func tenantAccessSchema(action string) schema {
	return envelopeSchema(action, schema{
		typeRule("object"),
		propertiesRule(property{"tenant", schema{typeRule("string"), minLengthRule(1), maxLengthRule(255)}}),
		requiredRule("tenant"),
		closedRule("tenant"),
	})
}

func writeFlavorAccess(w http.ResponseWriter, flavorID string, projects []string) {
	entries := make([]flavorAccessEntry, len(projects))
	for i, project := range projects {
		entries[i] = flavorAccessEntry{FlavorID: flavorID, TenantID: project}
	}
	writeJSON(w, http.StatusOK, struct {
		FlavorAccess []flavorAccessEntry `json:"flavor_access"`
	}{FlavorAccess: entries})
}

func (h handler) listFlavorAccess(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-flavor-access", nil) {
		return
	}
	flavorID := pathParam(r, "flavorID")
	projects, err := h.service.FlavorProjects(scope.flavorAccess(), flavorID)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeFlavorAccess(w, flavorID, projects)
}

func readAction(w http.ResponseWriter, r *http.Request, operation string) (string, pyValue, bool) {
	data, ok := readRequestBody(w, r, operation)
	if !ok {
		return "", pyValue{}, false
	}
	return peekAction(w, data)
}

func peekAction(w http.ResponseWriter, data []byte) (string, pyValue, bool) {
	peeked, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return "", pyValue{}, false
	}
	switch {
	case peeked.kind == pyDict && len(peeked.keys) == 1:
	case (peeked.kind == pyDict || peeked.kind == pyList) && len(peeked.keys)+len(peeked.items) != 1,
		peeked.kind == pyString && utf8.RuneCountInString(peeked.text) != 1:
		writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
		return "", pyValue{}, false
	default:
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return "", pyValue{}, false
	}
	return peeked.keys[0], peeked, true
}

func (h handler) flavorAction(w http.ResponseWriter, r *http.Request, scope requestScope) {
	action, peeked, ok := readAction(w, r, "flavor action")
	if !ok {
		return
	}
	switch action {
	case "addTenantAccess", "removeTenantAccess":
		h.changeFlavorAccess(w, r, scope, action, peeked)
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+action)
	}
}

func (h handler) changeFlavorAccess(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string, body pyValue,
) {
	if !validateNovaBody(w, body, tenantAccessSchema(action)) {
		return
	}
	rule := "os_compute_api:os-flavor-access:add_tenant_access"
	if action == "removeTenantAccess" {
		rule = "os_compute_api:os-flavor-access:remove_tenant_access"
	}
	if !h.authorize(w, scope, rule, policy.Target{}) {
		return
	}
	flavorID := pathParam(r, "flavorID")
	tenant := body.fields[action].fields["tenant"].text
	var projects []string
	var err error
	if action == "addTenantAccess" {
		if !h.projectExists(tenant) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Project ID "+tenant+" is not a valid project.")
			return
		}
		projects, err = h.service.AddFlavorAccess(scope.flavorAccess(), flavorID, tenant, scope.version.atLeast(7))
	} else {
		projects, err = h.service.RemoveFlavorAccess(scope.flavorAccess(), flavorID, tenant)
	}
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeFlavorAccess(w, flavorID, projects)
}
