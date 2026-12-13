package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const serverTagsMicroversion = 26

var (
	serverTagSchema = schema{
		typeRule("string"),
		patternRule(anchoredPattern("^[^,/]*$", `^[^,/]*$`)),
		minLengthRule(1),
		maxLengthRule(domaincompute.MaxServerTagLen),
	}
	serverTagsSchema = schema{
		typeRule("object"),
		propertiesRule(property{"tags", schema{
			typeRule("array"),
			itemsRule(serverTagSchema),
			maxItemsRule(domaincompute.MaxServerTags),
		}}),
		requiredRule("tags"),
		closedRule("tags"),
	}
	serverTagSchemaNull = schema{typeRule("null")}
)

type serverTagsBody struct {
	Tags []string `json:"tags"`
}

func (h handler) withServerTags(
	next func(http.ResponseWriter, *http.Request, requestScope),
) func(http.ResponseWriter, *http.Request, requestScope) {
	return func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if !scope.version.atLeast(serverTagsMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
			return
		}
		next(w, r, scope)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L36-L41
func (h handler) authorizeServerTags(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string,
) (requestScope, bool) {
	serverID := pathParam(r, "serverID")
	owner, found := h.service.Owner(serverID)
	if !found {
		owner, found = h.service.DeletedOwner(serverID)
	}
	if !found {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Instance "+serverID+" has no mapping to a cell.")
		return scope, false
	}
	if !h.authorize(w, scope, action, policy.Target{"project_id": owner.ProjectID}) {
		return scope, false
	}
	return scope.onProject(owner.ProjectID), true
}

func (h handler) listServerTags(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:index")
	if !allowed {
		return
	}
	tags, err := h.service.Tags(scope.projectID, pathParam(r, "serverID"))
	if err != nil {
		writeServerTagError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serverTagsBody{Tags: nonNilTags(tags)})
}

func (h handler) showServerTag(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:show")
	if !allowed {
		return
	}
	serverID, tag := pathParam(r, "serverID"), pathParam(r, "tag")
	exists, err := h.service.HasTag(scope.projectID, serverID, tag)
	switch {
	case err != nil:
		writeServerTagError(w, r, err)
	case !exists:
		writeFault(w, http.StatusNotFound, "itemNotFound", "Server "+serverID+" has no tag '"+tag+"'")
	default:
		writeEmpty(w, http.StatusNoContent)
	}
}

func (h handler) replaceServerTags(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "server tags")
	if !ok || !validateNovaBody(w, body, serverTagsSchema) {
		return
	}
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:update_all")
	if !allowed {
		return
	}
	requested := make([]string, len(body.fields["tags"].items))
	for i, item := range body.fields["tags"].items {
		requested[i] = item.text
	}
	tags, err := h.service.ReplaceTags(scope.projectID, pathParam(r, "serverID"), requested)
	if err != nil {
		writeServerTagError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serverTagsBody{Tags: nonNilTags(tags)})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L108-L156
func (h handler) addServerTag(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "server tag")
	if !ok || !validateNovaBody(w, body, serverTagSchemaNull) {
		return
	}
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:update")
	if !allowed {
		return
	}
	serverID, tag := pathParam(r, "serverID"), pathParam(r, "tag")
	created, err := h.service.AddTag(scope.projectID, serverID, tag)
	if errors.Is(err, appcompute.ErrInvalidTag) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Tag '"+tag+"' is invalid. It must be a non empty "+
			"string without characters '/' and ','. Validation error message: "+
			serverTagSchema.check(pyValue{kind: pyString, text: tag}, nil).message)
		return
	}
	if err != nil {
		writeServerTagError(w, r, err)
		return
	}
	status := http.StatusNoContent
	if created {
		status = http.StatusCreated
		w.Header().Set("Location",
			h.serverLinks(r, serverID, computeProjectPath(scope.pathProject))[0].Href+"/tags/"+tag)
	}
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(status)
}

func (h handler) deleteServerTag(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:delete")
	if !allowed {
		return
	}
	serverID, tag := pathParam(r, "serverID"), pathParam(r, "tag")
	err := h.service.DeleteTag(scope.projectID, serverID, tag)
	if errors.Is(err, appcompute.ErrTagNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Instance "+serverID+" has no tag '"+tag+"'")
		return
	}
	if err != nil {
		writeServerTagError(w, r, err)
		return
	}
	writeEmpty(w, http.StatusNoContent)
}

func (h handler) deleteServerTags(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServerTags(w, r, scope, "os_compute_api:os-server-tags:delete_all")
	if !allowed {
		return
	}
	if err := h.service.DeleteTags(scope.projectID, pathParam(r, "serverID")); err != nil {
		writeServerTagError(w, r, err)
		return
	}
	writeEmpty(w, http.StatusNoContent)
}

func writeServerTagError(w http.ResponseWriter, r *http.Request, err error) {
	var stateErr *appcompute.InvalidStateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrTagLimit):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server tags.")
	}
}

func nonNilTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}
