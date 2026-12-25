package compute

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	serverSharesMicroversion = 97
	serverSharesPolicyPrefix = "os_compute_api:os-server-shares:"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_shares.py
var createShareSchema = envelopeSchema("share", schema{
	typeRule("object"),
	propertiesRule(
		property{"share_id", schema{typeRule("string"), uuidFormatRule()}},
		property{"tag", schema{
			typeRule("string"),
			minLengthRule(1),
			maxLengthRule(255),
			patternRule(anchoredPattern("^[a-zA-Z0-9-]*$", `^[a-zA-Z0-9-]*$`)),
		}},
	),
	requiredRule("share_id"),
	closedRule("share_id", "tag"),
})

type shareBody struct {
	ShareID        string  `json:"share_id"`
	Status         string  `json:"status"`
	Tag            string  `json:"tag"`
	ExportLocation *string `json:"export_location,omitempty"`
	UUID           string  `json:"uuid,omitempty"`
}

func describeShare(mapping domaincompute.ShareMapping, admin bool) map[string]shareBody {
	body := shareBody{ShareID: mapping.ShareID, Status: mapping.Status, Tag: mapping.Tag}
	if admin {
		body.ExportLocation, body.UUID = &mapping.ExportLocation, mapping.UUID
	}
	return map[string]shareBody{"share": body}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_shares.py
func (h handler) registerServerShares(router chi.Router, prefix string) {
	route := func(next func(http.ResponseWriter, *http.Request, requestScope)) http.HandlerFunc {
		return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
			if !scope.version.atLeast(serverSharesMicroversion) {
				writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
				return
			}
			next(w, r, scope)
		})
	}
	shares := prefix + "/servers/{serverID}/shares"
	router.Get(shares, route(h.listShares))
	router.Post(shares, route(h.attachShare))
	router.Get(shares+"/{shareID}", route(h.showShare))
	router.Delete(shares+"/{shareID}", route(h.detachShare))
}

func emptyShareQuery(w http.ResponseWriter, r *http.Request) bool {
	if fault := unexpectedQueryFault(r.URL.RawQuery, nil); fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return false
	}
	return true
}

func (h handler) listShares(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !emptyShareQuery(w, r) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, serverSharesPolicyPrefix+"index")
	if !allowed {
		return
	}
	mappings, err := h.service.ListShares(scope.projectID, pathParam(r, "serverID"))
	if err != nil {
		writeShareError(w, r, err)
		return
	}
	shares := make([]shareBody, len(mappings))
	for i, mapping := range mappings {
		shares[i] = describeShare(mapping, false)["share"]
	}
	writeJSON(w, http.StatusOK, map[string][]shareBody{"shares": shares})
}

func (h handler) showShare(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !emptyShareQuery(w, r) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, serverSharesPolicyPrefix+"show")
	if !allowed {
		return
	}
	mapping, err := h.service.GetShare(scope.projectID, pathParam(r, "serverID"), pathParam(r, "shareID"))
	if err != nil {
		writeShareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, describeShare(mapping, scope.admin))
}

func (h handler) attachShare(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "share")
	if !ok || !validateNovaBody(w, body, createShareSchema) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, serverSharesPolicyPrefix+"create")
	if !allowed {
		return
	}
	fields := body.fields["share"].fields
	spec := appcompute.ShareAttach{ShareID: strings.ToLower(fields["share_id"].text)}
	if tag, ok := fields["tag"]; ok {
		spec.Tag = tag.text
	}
	mapping, err := h.service.AttachShare(scope.actionRequest(), pathParam(r, "serverID"), spec)
	if err != nil {
		writeShareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, describeShare(mapping, scope.admin))
}

func (h handler) detachShare(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, serverSharesPolicyPrefix+"delete")
	if !allowed {
		return
	}
	err := h.service.DetachShare(scope.actionRequest(), pathParam(r, "serverID"), pathParam(r, "shareID"))
	if err != nil {
		writeShareError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusOK)
}

var shareFaultKinds = map[int]string{
	http.StatusNotFound: "itemNotFound",
	http.StatusConflict: "conflictingRequest",
}

func writeShareError(w http.ResponseWriter, r *http.Request, err error) {
	var refused *appcompute.ShareError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &refused):
		writeFault(w, refused.Code, shareFaultKinds[refused.Code], refused.Message)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's shares.")
	}
}
