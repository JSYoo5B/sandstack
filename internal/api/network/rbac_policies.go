package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	rbacCreatePolicyRule = "((((rule:create_rbac_policy and rule:create_rbac_policy:object_type) and " +
		"rule:create_rbac_policy:object_id) and rule:create_rbac_policy:target_tenant) and " +
		"rule:create_rbac_policy:action) is disallowed by policy"
	rbacUpdatePolicyRule = "(rule:update_rbac_policy and rule:update_rbac_policy:target_tenant) is disallowed by policy"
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
	router.Post(Path+"/rbac-policies", h.withProject(withEmptyQuery(h.createRBACPolicy)))
	router.Get(Path+"/rbac-policies/{policyID}", h.withProject(withEmptyQuery(h.showRBACPolicy)))
	router.Put(Path+"/rbac-policies/{policyID}", h.withProject(withEmptyQuery(h.updateRBACPolicy)))
	router.Delete(Path+"/rbac-policies/{policyID}", h.withProject(withEmptyQuery(h.deleteRBACPolicy)))
}

func (h handler) listRBACPolicies(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The RBAC policy list query is malformed.")
		return
	}
	var invalid []string
	for _, key := range orderedQueryKeys(r.URL.RawQuery) {
		switch {
		case slices.Contains(rbacPolicyFilterKeys, key), key == "limit", key == "marker", key == "page_reverse":
		case key == "fields", key == "sort_key", key == "sort_dir":
			writeError(w, http.StatusBadRequest, "BadRequest",
				"SandStack does not support fields, sort_key, or sort_dir on RBAC policy lists.")
			return
		default:
			invalid = append(invalid, key)
		}
	}
	if len(invalid) > 0 {
		encoded, _ := json.Marshal(invalid)
		writeError(w, http.StatusBadRequest, "HTTPBadRequest",
			pythonRepr(encoded)+" is invalid attribute for filtering")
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

	policies := h.service.ListRBACPolicies(projectID, app.RBACPolicyFilter{
		IDs:            query["id"],
		ObjectTypes:    objectTypes,
		ObjectIDs:      query["object_id"],
		TargetProjects: query["target_tenant"],
		Actions:        query["action"],
		ProjectIDs:     query["project_id"],
		TenantIDs:      query["tenant_id"],
	})
	response := struct {
		RBACPolicies []rbacPolicyBody `json:"rbac_policies"`
	}{RBACPolicies: make([]rbacPolicyBody, len(policies))}
	for i, policy := range policies {
		response.RBACPolicies[i] = describeRBACPolicy(policy)
	}
	writeJSON(w, http.StatusOK, response)
}

func orderedQueryKeys(rawQuery string) []string {
	var keys []string
	for part := range strings.SplitSeq(rawQuery, "&") {
		if part == "" {
			continue
		}
		key, _, _ := strings.Cut(part, "=")
		decoded, err := url.QueryUnescape(key)
		if err != nil {
			decoded = key
		}
		if !slices.Contains(keys, decoded) {
			keys = append(keys, decoded)
		}
	}
	return keys
}

func (h handler) createRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "RBAC policy")
	if !ok {
		return
	}
	request, err := parseCreateRBACPolicy(data, projectID)
	if err != nil {
		writeRBACRequestError(w, err)
		return
	}
	if request.TargetProject == domain.RBACTargetAllProjects || request.Action == domain.RBACActionAccessExternal {
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", rbacCreatePolicyRule)
		return
	}

	policy, err := h.service.CreateRBACPolicy(projectID, request)
	var invalidGroup *app.RBACSecurityGroupInvalidError
	if errors.As(err, &invalidGroup) {
		reason := "Only admins can manipulate policies on objects they do not own"
		if invalidGroup.Missing {
			reason = "'NoneType' object is not subscriptable"
		}
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+reason+".")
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
	writeJSON(w, http.StatusCreated, rbacPolicyResponse{RBACPolicy: describeRBACPolicy(policy)})
}

func (h handler) showRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	policyID := pathParam(r, "policyID")
	policy, err := h.service.GetRBACPolicy(projectID, policyID)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to read the RBAC policy.")
		return
	}
	writeJSON(w, http.StatusOK, rbacPolicyResponse{RBACPolicy: describeRBACPolicy(policy)})
}

func (h handler) updateRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "RBAC policy")
	if !ok {
		return
	}
	target, err := parseUpdateRBACPolicy(data)
	if err != nil {
		writeRBACRequestError(w, err)
		return
	}
	policyID := pathParam(r, "policyID")
	original, err := h.service.GetRBACPolicy(projectID, policyID)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if target == domain.RBACTargetAllProjects {
		writeError(w, http.StatusForbidden, "PolicyNotAuthorized", rbacUpdatePolicyRule)
		return
	}

	policy, err := h.service.UpdateRBACPolicyTarget(projectID, policyID, target)
	if errors.Is(err, app.ErrRBACPolicyNotFound) {
		writeRBACPolicyNotFound(w, policyID)
		return
	}
	if errors.Is(err, app.ErrRBACNetworkNotOwned) {
		writeRBACPolicyInUse(w, original.ObjectID, "Only admins can manipulate policies on networks they do not own")
		return
	}
	if errors.Is(err, app.ErrRBACPolicyInUse) {
		writeRBACPolicyInUse(w, original.ObjectID, rbacSharingInUseDetail(original.ObjectID, err))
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
	writeJSON(w, http.StatusOK, rbacPolicyResponse{RBACPolicy: describeRBACPolicy(policy)})
}

func (h handler) deleteRBACPolicy(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}

	policyID := pathParam(r, "policyID")
	original, err := h.service.GetRBACPolicy(projectID, policyID)
	if err == nil {
		err = h.service.DeleteRBACPolicy(projectID, policyID)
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
