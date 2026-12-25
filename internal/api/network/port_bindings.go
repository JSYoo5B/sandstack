package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/portbindings_extended.py#L74-L120
var hostBindingAttributes = []attributeSpec{
	{name: "host", post: true, put: true, required: true},
	{name: "vif_type"},
	{name: "vif_details"},
	{name: "vnic_type", post: true, put: true, check: checkBindingVNICType},
	{name: "profile", post: true, put: true, check: checkBindingProfileType},
	{name: "status"},
	{name: "project_id", post: true, check: checkStringAttribute},
	{name: "tenant_id", post: true},
}

type hostBindingBody struct {
	Host       string          `json:"host"`
	VIFType    string          `json:"vif_type"`
	VNICType   string          `json:"vnic_type"`
	Status     string          `json:"status"`
	Profile    json.RawMessage `json:"profile"`
	VIFDetails *vifDetails     `json:"vif_details"`
}

type hostBindingResponse struct {
	Binding any `json:"binding"`
}

func (h handler) registerPortBindings(router chi.Router) {
	collection := Path + "/ports/{portID}/bindings"
	router.Get(collection, h.withProject(h.listPortBindings))
	router.Post(collection, h.withProject(h.createPortBinding))
	router.Get(collection+"/{host}", h.withProject(h.showPortBinding))
	router.Put(collection+"/{host}", h.withProject(h.updatePortBinding))
	router.Delete(collection+"/{host}", h.withProject(h.deletePortBinding))
	router.Put(collection+"/{host}/activate", h.withProject(h.activatePortBinding))
}

func describeHostBinding(binding app.HostBinding) hostBindingBody {
	return hostBindingBody{
		Host: binding.Host, VIFType: binding.VIFType(), VNICType: binding.VNIC(), Status: binding.Status(),
		Profile: describeBindingProfile(binding.PortBinding), VIFDetails: describeVIFDetails(binding.PortBinding),
	}
}

func checkBindingVNICType(field string, value json.RawMessage) error {
	var vnic string
	if !decodeCreateField(value, &vnic) || !slices.Contains(vnicTypes, vnic) {
		return invalidAttribute(field, pythonText(value)+" is not in valid_values")
	}
	return nil
}

func checkBindingProfileType(field string, value json.RawMessage) error {
	if _, reason := parseBindingProfile(value); reason != "" {
		return invalidAttribute(field, reason)
	}
	return nil
}

func (h handler) readHostBinding(
	w http.ResponseWriter, r *http.Request, projectID string, create bool,
) (app.HostBindingChange, bool) {
	var change app.HostBindingChange
	data, ok := readCreateBody(w, r, "port binding")
	if !ok || h.policyCaller(r).rejectForeignProject(w, data, "binding", projectID) {
		return change, false
	}
	if err := checkRequestAttributes(data, "binding", hostBindingAttributes, create); err != nil {
		writeRequestError(w, err)
		return change, false
	}
	var body struct {
		Binding map[string]json.RawMessage `json:"binding"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		writeInternalError(w)
		return change, false
	}
	var host any
	if raw, found := body.Binding["host"]; found && json.Unmarshal(raw, &host) == nil && !emptyValue(host) {
		change.Host = pythonText(raw)
	}
	change.NullHost = host == nil
	if raw, found := body.Binding["vnic_type"]; found {
		vnic := pythonText(raw)
		change.VNICType = &vnic
	}
	if raw, found := body.Binding["profile"]; found {
		change.Profile, _ = parseBindingProfile(raw)
		change.ProfileRefusal = checkBindingProfile(change.Profile)
	}
	return change, true
}

// seesBindingPort hides a port the caller cannot read. Neutron finds only the
// project's own ports and those on its networks, unless the caller holds the
// admin or service role.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2875-L2901
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L118-L137
func (h handler) seesBindingPort(w http.ResponseWriter, r *http.Request, projectID string) bool {
	portID := pathParam(r, "portID")
	target, found := h.service.PortTarget(portID)
	if found && (h.policyCaller(r).global || app.TargetOwner(target) == projectID ||
		target["network:project_id"] == projectID) {
		return true
	}
	writePortBindingError(w, portID, "", app.ErrPortNotFound)
	return false
}

func (h handler) listPortBindings(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The port binding list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "host", "vif_type", "vnic_type", "status") {
		return
	}
	options, ok := parseLegacyListOptions(w, query)
	if !ok {
		return
	}
	if !h.seesBindingPort(w, r, projectID) {
		return
	}
	portID := pathParam(r, "portID")
	page, err := h.service.ListPortBindings(portID, app.HostBindingFilter{
		Hosts: query["host"], VIFTypes: query["vif_type"], VNICTypes: query["vnic_type"], Statuses: query["status"],
	}, options)
	if err != nil {
		writePortBindingError(w, portID, "", err)
		return
	}
	var shown []string
	response := struct {
		Bindings []any      `json:"bindings"`
		Links    []pageLink `json:"bindings_links,omitempty"`
	}{Bindings: []any{}}
	if h.policyCaller(r).allowed("get_port_binding", policy.Target{}) {
		fields := requestedFields(query)
		for _, binding := range page.Items {
			shown = append(shown, binding.Host)
			response.Bindings = append(response.Bindings, selectFields(describeHostBinding(binding), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/ports/"+url.PathEscape(portID)+"/bindings", shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) findPortBinding(w http.ResponseWriter, r *http.Request, projectID string) (app.HostBinding, bool) {
	if !h.seesBindingPort(w, r, projectID) {
		return app.HostBinding{}, false
	}
	portID, host := pathParam(r, "portID"), pathParam(r, "host")
	binding, err := h.service.GetPortBinding(portID, host)
	if err != nil {
		writePortBindingError(w, portID, host, err)
		return app.HostBinding{}, false
	}
	return binding, true
}

func (h handler) showPortBinding(w http.ResponseWriter, r *http.Request, projectID string) {
	binding, ok := h.findPortBinding(w, r, projectID)
	if !ok || !h.policyCaller(r).authorizeShow(w, "get_port_binding", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, hostBindingResponse{
		Binding: selectFields(describeHostBinding(binding), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) createPortBinding(w http.ResponseWriter, r *http.Request, projectID string) {
	create, ok := h.readHostBinding(w, r, projectID, true)
	if !ok || !h.policyCaller(r).authorizeCreate(w, "create_port_binding", nil, policy.Target{}) {
		return
	}
	portID := pathParam(r, "portID")
	binding, err := h.service.CreatePortBinding(portID, create)
	if err != nil {
		writePortBindingError(w, portID, create.Host, err)
		return
	}
	writeJSON(w, http.StatusCreated, hostBindingResponse{Binding: describeHostBinding(binding)})
}

// Neutron has no update_port_binding rule. The default rule admits an
// administrator and fails for anyone else, since a binding names no project.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L331-L376
func (h handler) updatePortBinding(w http.ResponseWriter, r *http.Request, projectID string) {
	changes, ok := h.readHostBinding(w, r, projectID, false)
	if !ok {
		return
	}
	if _, ok := h.findPortBinding(w, r, projectID); !ok {
		return
	}
	if !h.policyCaller(r).admin() {
		writeError(w, http.StatusInternalServerError, "PolicyCheckError",
			"Failed to check policy project_id:%(project_id)s because Unable to verify "+
				"match:%(project_id)s as the parent resource: project was not found.")
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "bindings")
	if !ok {
		return
	}
	portID, host := pathParam(r, "portID"), pathParam(r, "host")
	binding, err := h.service.UpdatePortBinding(portID, host, changes, ifMatch)
	if err != nil {
		writePortBindingError(w, portID, host, err)
		return
	}
	writeJSON(w, http.StatusOK, hostBindingResponse{Binding: describeHostBinding(binding)})
}

func (h handler) deletePortBinding(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	if _, ok := h.findPortBinding(w, r, projectID); !ok ||
		!h.policyCaller(r).authorizeChange(w, "delete_port_binding", "get_port_binding", nil, policy.Target{}) {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "bindings")
	if !ok {
		return
	}
	portID, host := pathParam(r, "portID"), pathParam(r, "host")
	if err := h.service.DeletePortBinding(portID, host, ifMatch); err != nil {
		writePortBindingError(w, portID, host, err)
		return
	}
	writeNoContent(w)
}

// The action takes no body, so that Neutron fails on one, and answers with the
// bare binding.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L227-L269
func (h handler) activatePortBinding(w http.ResponseWriter, r *http.Request, projectID string) {
	var body any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeInternalError(w)
		return
	}
	if _, ok := h.findPortBinding(w, r, projectID); !ok ||
		!h.policyCaller(r).authorizeMemberAction(w, "activate", "get_port_binding", policy.Target{}) {
		return
	}
	if body != nil {
		writeInternalError(w)
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "bindings")
	if !ok {
		return
	}
	portID, host := pathParam(r, "portID"), pathParam(r, "host")
	binding, err := h.service.ActivatePortBinding(portID, host, ifMatch)
	if err != nil {
		writePortBindingError(w, portID, host, err)
		return
	}
	writeJSON(w, http.StatusOK, describeHostBinding(binding))
}

func writePortBindingError(w http.ResponseWriter, portID, host string, err error) {
	var refusal portBindingError
	switch {
	case errors.As(err, &refusal):
		writeError(w, http.StatusBadRequest, refusal.kind, refusal.message)
	case errors.Is(err, app.ErrPortNotFound):
		writePortError(w, portID, err)
	case errors.Is(err, app.ErrPortBindingOwner):
		writeError(w, http.StatusBadRequest, "BadRequest", fmt.Sprintf("Bad port request: Invalid port %s. "+
			"Operation only valid on compute and shared filesystem ports.", portID))
	case errors.Is(err, app.ErrPortBindingMissing):
		writeError(w, http.StatusNotFound, "PortBindingNotFound",
			fmt.Sprintf("Binding for port %s for host %s could not be found.", portID, host))
	case errors.Is(err, app.ErrPortBindingExists):
		writeError(w, http.StatusConflict, "PortBindingAlreadyExists",
			fmt.Sprintf("Binding for port %s on host %s already exists.", portID, host))
	case errors.Is(err, app.ErrPortBindingActive):
		writeError(w, http.StatusConflict, "PortBindingAlreadyActive",
			fmt.Sprintf("Binding for port %s on host %s is already active.", portID, host))
	case errors.Is(err, app.ErrPortBindingFailed):
		writeError(w, http.StatusInternalServerError, "PortBindingError",
			fmt.Sprintf("Binding for port %s on host %s could not be created or updated.", portID, host))
	default:
		writeInternalError(w)
	}
}
