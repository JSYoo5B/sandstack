package network

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	defaultStatefulnessCollection = "security-groups-default-statefulness"
	defaultStatefulnessResource   = "security_groups_default_statefulness"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/security_groups_default_statefulness.py
var defaultStatefulnessAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "project_id", post: true, check: checkStringOrNoneAttribute},
		{name: "stateful", post: true, put: true, check: checkBooleanAttribute},
		{name: "tenant_id", post: true, check: checkStringOrNoneAttribute},
	},
)

func checkStringOrNoneAttribute(field string, value json.RawMessage) error {
	if isNull(value) {
		return nil
	}
	return checkStringAttribute(field, value)
}

func (h handler) registerDefaultStatefulness(router chi.Router) {
	path := Path + "/" + defaultStatefulnessCollection
	router.Get(path, h.withProject(h.listDefaultStatefulness))
	router.Post(path, h.withProject(h.createDefaultStatefulness))
	router.Get(path+"/{settingID}", h.withProject(h.showDefaultStatefulness))
	router.Put(path+"/{settingID}", h.withProject(h.updateDefaultStatefulness))
	router.Delete(path+"/{settingID}", h.withProject(h.deleteDefaultStatefulness))
}

// createDefaultStatefulness never stores a setting. The resource and its
// collection share a name, so after preparing the body Neutron reads the
// attributes as a list of items and fails.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L458-L475
func (h handler) createDefaultStatefulness(w http.ResponseWriter, r *http.Request, projectID string) {
	if h.acceptDefaultStatefulness(w, r, projectID, true) {
		writeBulkFailure(w)
	}
}

func (h handler) updateDefaultStatefulness(w http.ResponseWriter, r *http.Request, projectID string) {
	if h.acceptDefaultStatefulness(w, r, projectID, false) {
		writeDefaultStatefulnessNotFound(w, r)
	}
}

func (h handler) acceptDefaultStatefulness(
	w http.ResponseWriter, r *http.Request, projectID string, create bool,
) bool {
	data, ok := readCreateBody(w, r, "security group default statefulness")
	if !ok || h.policyCaller(r).rejectForeignProject(w, data, defaultStatefulnessResource, projectID) {
		return false
	}
	err := checkRequestAttributes(data, defaultStatefulnessResource, defaultStatefulnessAttributeSpecs, create)
	if err == nil {
		return true
	}
	if !writeRequestError(w, err) {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
	}
	return false
}

func (h handler) showDefaultStatefulness(w http.ResponseWriter, r *http.Request, _ string) {
	writeDefaultStatefulnessNotFound(w, r)
}

func (h handler) deleteDefaultStatefulness(w http.ResponseWriter, r *http.Request, _ string) {
	if requireEmptyDeleteBody(w, r) {
		writeDefaultStatefulnessNotFound(w, r)
	}
}

func (h handler) listDefaultStatefulness(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The default statefulness list query is malformed.")
		return
	}
	converters := filterConverters{"stateful": checkBooleanFilter}
	if rejectFilters(w, r.URL.RawQuery, converters, "id", "project_id", "tenant_id", "stateful") {
		return
	}
	if _, ok := parseLegacyListOptions(w, query, "id", "project_id", "tenant_id", "stateful"); !ok {
		return
	}
	response := map[string]any{defaultStatefulnessResource: []any{}}
	if links := h.shownLinks(r, Path+"/"+defaultStatefulnessCollection, nil); len(links) > 0 {
		response[defaultStatefulnessResource+"_links"] = links
	}
	writeJSON(w, http.StatusOK, response)
}

func writeDefaultStatefulnessNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "SecurityGroupDefaultStatefulnessNotFound",
		fmt.Sprintf("Security group default statefulness %s could not be found.", pathParam(r, "settingID")))
}
