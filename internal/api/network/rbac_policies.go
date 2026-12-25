package network

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

var (
	rbacCreatePolicyAttributes = []app.PolicyAttribute{
		{Name: "object_type"}, {Name: "object_id"}, {Name: "target_tenant"}, {Name: "action"},
	}
	rbacUpdatePolicyAttributes = []app.PolicyAttribute{{Name: "target_tenant"}}
)

var rbacPolicyFilterKeys = []string{
	"id", "object_type", "object_id", "target_tenant", "tenant_id", "action", "project_id",
}

type rbacPolicyBody struct {
	ID           string `json:"id"`
	ProjectID    string `json:"project_id"`
	TenantID     string `json:"tenant_id"`
	ObjectType   string `json:"object_type"`
	ObjectID     string `json:"object_id"`
	TargetTenant string `json:"target_tenant"`
	Action       string `json:"action"`
}

type rbacPolicyResponse struct {
	RBACPolicy rbacPolicyBody `json:"rbac_policy"`
}

func describeRBACPolicy(policy domain.RBACPolicy) rbacPolicyBody {
	return rbacPolicyBody{
		ID:           policy.ID,
		ProjectID:    policy.ProjectID,
		TenantID:     policy.ProjectID,
		ObjectType:   policy.ObjectType,
		ObjectID:     policy.ObjectID,
		TargetTenant: policy.TargetProject,
		Action:       policy.Action,
	}
}

func (h handler) registerRBACPolicies(router chi.Router) {
	router.Get(Path+"/rbac-policies", h.withProject(h.listRBACPolicies))
	router.Post(Path+"/rbac-policies", h.withProject(h.createRBACPolicy))
	router.Get(Path+"/rbac-policies/{policyID}", h.withProject(h.showRBACPolicy))
	router.Put(Path+"/rbac-policies/{policyID}", h.withProject(h.updateRBACPolicy))
	router.Delete(Path+"/rbac-policies/{policyID}", h.withProject(h.deleteRBACPolicy))
}

func (h handler) listRBACPolicies(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The RBAC policy list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, rbacPolicyFilterKeys...) {
		return
	}
	if _, err := parseSort(query); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	objectTypes := make([]string, 0, len(query["object_type"]))
	for _, value := range query["object_type"] {
		objectType, err := convertRBACObjectTypeText(value)
		if err != nil {
			writeRBACRequestError(w, err)
			return
		}
		objectTypes = append(objectTypes, objectType)
	}

	fields := requestedFields(query)
	caller := h.policyCaller(r)
	policies := h.service.ListRBACPolicies(projectID, app.RBACPolicyFilter{
		IDs:            query["id"],
		ObjectTypes:    objectTypes,
		ObjectIDs:      query["object_id"],
		TargetProjects: query["target_tenant"],
		Actions:        query["action"],
		ProjectIDs:     query["project_id"],
		TenantIDs:      query["tenant_id"],
		AllProjects:    caller.global,
	})
	response := struct {
		RBACPolicies []any `json:"rbac_policies"`
	}{RBACPolicies: make([]any, 0, len(policies))}
	for _, policy := range policies {
		target, _ := h.service.RBACPolicyTarget(policy.ID)
		if caller.allowed("get_rbac_policy", target) {
			response.RBACPolicies = append(response.RBACPolicies, selectFields(describeRBACPolicy(policy), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) createRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "RBAC policy")
	if !ok {
		return
	}
	caller := h.policyCaller(r)
	if failMisnamedBulk(w, data, "rbac_policy", func(item []byte) bool {
		_, _, err := caller.parseCreateRBACPolicy(item, projectID)
		if err != nil {
			writeRBACRequestError(w, err)
		}
		return err == nil
	}) {
		return
	}
	request, projectID, err := caller.parseCreateRBACPolicy(data, projectID)
	if err != nil {
		writeRBACRequestError(w, err)
		return
	}
	target := policy.Target{
		"project_id": projectID, "tenant_id": projectID, "object_type": request.ObjectType,
		"object_id": request.ObjectID, "target_tenant": request.TargetProject,
		"target_project": request.TargetProject, "action": request.Action,
	}
	if !caller.authorizeCreate(w, "create_rbac_policy", rbacCreatePolicyAttributes, target) {
		return
	}

	request.Admin = caller.admin()
	created, err := h.service.CreateRBACPolicy(projectID, request)
	var invalidGroup *app.RBACSecurityGroupInvalidError
	if errors.As(err, &invalidGroup) {
		reason := "Only admins can manipulate policies on objects they do not own"
		if invalidGroup.Missing {
			reason = "'NoneType' object is not subscriptable"
		}
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+reason+".")
		return
	}
	var unavailableScope *app.RBACScopeUnavailableError
	if errors.As(err, &unavailableScope) {
		writeRBACScopeUnavailable(w, unavailableScope.SubnetPoolID)
		return
	}
	if errors.Is(err, app.ErrRBACPolicyOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['rbac_policy'].")
		return
	}
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeError(w, http.StatusBadRequest, "InvalidInput",
			fmt.Sprintf("Invalid input for operation: Network %s could not be found.", request.ObjectID))
		return
	}
	if errors.Is(err, app.ErrRBACNetworkNotOwned) {
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: Only admins can manipulate policies on networks they do not own.")
		return
	}
	if errors.Is(err, app.ErrRBACInvalidAction) {
		writeError(w, http.StatusBadRequest, "InvalidActionForType", fmt.Sprintf(
			"Invalid action '%s' for object type '%s'. Valid actions: %s",
			request.Action, request.ObjectType, pythonTuple(app.RBACActions(request.ObjectType))))
		return
	}
	if errors.Is(err, app.ErrRBACPolicyDuplicate) {
		writeError(w, http.StatusConflict, "DuplicateRbacPolicy", "An RBAC policy already exists with those values.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to create the RBAC policy.")
		return
	}
	writeJSON(w, http.StatusCreated, rbacPolicyResponse{RBACPolicy: describeRBACPolicy(created)})
}

func (h handler) showRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	target, found := h.service.RBACPolicyTarget(policyID)
	policy, err := h.service.GetRBACPolicy(caller.acting(projectID, target, found), policyID)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to read the RBAC policy.")
		return
	}
	if !caller.authorizeShow(w, "get_rbac_policy", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		RBACPolicy any `json:"rbac_policy"`
	}{RBACPolicy: selectFields(describeRBACPolicy(policy), requestedFields(webob.Query(r.URL.RawQuery)))})
}

func (h handler) updateRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "RBAC policy")
	if !ok {
		return
	}
	targetProject, err := parseUpdateRBACPolicy(data)
	if err != nil {
		writeRBACRequestError(w, err)
		return
	}
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	target, found := h.service.RBACPolicyTarget(policyID)
	projectID = caller.acting(projectID, target, found)
	original, err := h.service.GetRBACPolicy(projectID, policyID)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	attributes := rbacUpdatePolicyAttributes
	if targetProject == "" {
		attributes = nil
	} else {
		target = withTarget(target, policy.Target{"target_tenant": targetProject, "target_project": targetProject})
	}
	if !caller.authorizeChange(w, "update_rbac_policy", "get_rbac_policy", attributes, target) {
		return
	}

	w, ifMatch, ok := refuseRevisionMatch(w, r, "rbac_policies")
	if !ok {
		return
	}
	updated, err := h.service.UpdateRBACPolicyTargetAs(projectID, policyID, targetProject, caller.admin(), ifMatch)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeRBACPolicyInUse(w, original.ObjectID, "Network "+original.ObjectID+" could not be found.")
		return
	}
	if errors.Is(err, app.ErrRBACNetworkNotOwned) {
		writeRBACPolicyInUse(w, original.ObjectID, "Only admins can manipulate policies on networks they do not own")
		return
	}
	if errors.Is(err, app.ErrRBACSecurityGroupInvalid) {
		writeRBACPolicyInUse(w, original.ObjectID, "Only admins can manipulate policies on objects they do not own")
		return
	}
	if errors.Is(err, app.ErrRBACPolicyInUse) {
		writeRBACPolicyInUse(w, original.ObjectID, rbacSharingInUseDetail(original.ObjectID, err))
		return
	}
	// Neutron's checks fail on the missing key, which reads as a policy in use.
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/rbac_db.py#L166-L183
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/rbac_db_mixin.py#L75-L93
	if errors.Is(err, app.ErrRBACPolicyTargetRequired) {
		writeRBACPolicyInUse(w, original.ObjectID, "'target_project'")
		return
	}
	if errors.Is(err, app.ErrRBACPolicyDuplicate) {
		writeError(w, http.StatusConflict, "DuplicateRbacPolicy", "An RBAC policy already exists with those values.")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to update the RBAC policy.")
		return
	}
	writeJSON(w, http.StatusOK, rbacPolicyResponse{RBACPolicy: describeRBACPolicy(updated)})
}

func (h handler) deleteRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	w, ifMatch, ok := refuseRevisionMatch(w, r, "rbac_policies")
	if !ok {
		return
	}
	policyID := pathParam(r, "policyID")
	caller := h.policyCaller(r)
	target, found := h.service.RBACPolicyTarget(policyID)
	projectID = caller.acting(projectID, target, found)
	original, err := h.service.GetRBACPolicy(projectID, policyID)
	if err == nil {
		if !caller.authorizeChange(w, "delete_rbac_policy", "get_rbac_policy", nil, target) {
			return
		}
		err = h.service.DeleteRBACPolicy(projectID, policyID, ifMatch)
	}
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if errors.Is(err, app.ErrRBACPolicyInUse) {
		writeRBACPolicyInUse(w, original.ObjectID, rbacSharingInUseDetail(original.ObjectID, err))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to delete the RBAC policy.")
		return
	}
	writeNoContent(w)
}

func writeRBACScopeUnavailable(w http.ResponseWriter, poolID string) {
	writeError(w, http.StatusBadRequest, "InvalidInput", fmt.Sprintf(
		"Invalid input for operation: Failed to create RBAC policy on object %s because target project "+
			"doesn't have access to associated address scope...", poolID))
}

func writeRBACPolicyInUse(w http.ResponseWriter, objectID, details string) {
	writeError(w, http.StatusConflict, "RbacPolicyInUse", fmt.Sprintf(
		"RBAC policy on object %s cannot be removed because other objects depend on it.\nDetails: %s",
		objectID, details))
}

func sharingInUseDetail(networkID string) string {
	return fmt.Sprintf("Unable to reconfigure sharing settings for network %s. Multiple projects are using it.",
		networkID)
}

func rbacSharingInUseDetail(objectID string, err error) string {
	if errors.Is(err, app.ErrRBACDefaultExternal) {
		return "Default external networks must be shared to everyone."
	}
	if errors.Is(err, app.ErrRBACExternalInUse) {
		return "There are routers attached to this network that depend on this policy for access."
	}
	var inUse *app.RBACPolicyInUseError
	if errors.As(err, &inUse) {
		return "project_id=" + inUse.TargetProject
	}
	return sharingInUseDetail(objectID)
}

func writeRBACPolicyNotFound(w http.ResponseWriter, policyID string) {
	writeError(w, http.StatusNotFound, "RbacPolicyNotFound",
		fmt.Sprintf("RBAC policy of type unknown with ID %s not found", policyID))
}

func writeRBACRequestError(w http.ResponseWriter, err error) {
	var attribute *resourceRequestError
	if errors.As(err, &attribute) {
		writeResourceRequestError(w, attribute)
		return
	}
	if errors.Is(err, errRBACObjectTypeFault) {
		writeInternalError(w)
		return
	}
	var invalid rbacRequestError
	if errors.As(err, &invalid) {
		writeError(w, http.StatusBadRequest, invalid.kind, invalid.message)
		return
	}
	writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
}

func pythonTuple(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = "'" + value + "'"
	}
	if len(quoted) == 1 {
		return "(" + quoted[0] + ",)"
	}
	return "(" + strings.Join(quoted, ", ") + ")"
}
