package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	policyLegacyProperties = pyDict{
		{key: "blob", value: pyDict{{key: "type", value: "string"}}},
		{key: "type", value: pyDict{{key: "type", value: "string"}, {key: "maxLength", value: int64(255)}}},
	}

	policyCreateLegacySchema = pyDict{
		{key: "type", value: "object"},
		{key: "properties", value: policyLegacyProperties},
		{key: "required", value: []any{"blob", "type"}},
		{key: "additionalProperties", value: true},
	}

	policyUpdateLegacySchema = pyDict{
		{key: "type", value: "object"},
		{key: "properties", value: policyLegacyProperties},
		{key: "minProperties", value: int64(1)},
		{key: "additionalProperties", value: true},
	}
)

func registerPolicies(router chi.Router, h handler) {
	policiesPath := identityPath + "/policies"
	policyPath := policiesPath + "/{policyID}"
	getAndHead(router, policiesPath, h.listPolicies)
	router.Post(policiesPath, h.createPolicy)
	getAndHead(router, policyPath, h.getPolicy)
	router.Patch(policyPath, h.updatePolicy)
	router.Delete(policyPath, h.deletePolicy)

	associationsPath := policyPath + "/OS-ENDPOINT-POLICY"
	getAndHead(router, associationsPath+"/endpoints", h.listPolicyEndpoints)
	for _, path := range []string{
		associationsPath + "/endpoints/{endpointID}",
		associationsPath + "/services/{serviceID}",
		associationsPath + "/services/{serviceID}/regions/{regionID}",
	} {
		getAndHead(router, path, h.checkPolicyAssociation)
		router.Put(path, h.setPolicyAssociation)
		router.Delete(path, h.removePolicyAssociation)
	}
	getAndHead(router, identityPath+"/endpoints/{endpointID}/OS-ENDPOINT-POLICY/policy", h.getEndpointPolicy)
}

func (h handler) listPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := h.service.ListPolicies(authToken(r),
		appidentity.NewListFilters(r.URL.Query(), appidentity.PolicyListFilters...))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_policies", "Unable to list policies.")
		return
	}
	bodies := make([]map[string]any, 0, len(policies))
	for _, policy := range policies {
		bodies = append(bodies, h.policyEntry(r, policy, identityPath+"/policies/"))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Policies []map[string]any `json:"policies"`
		Links    projectListLinks `json:"links"`
	}{Policies: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := h.service.GetPolicy(authToken(r), pathParam(r, "policyID"))
	h.writePolicy(w, r, http.StatusOK, policy, err, "identity:get_policy", identityPath+"/policies/")
}

func (h handler) createPolicy(w http.ResponseWriter, r *http.Request) {
	token, body, ok := h.policyBody(w, r)
	if !ok {
		return
	}
	policy, err := h.service.CreatePolicy(token, plainMember(body), func() error {
		return legacyValidateObject(policyCreateLegacySchema, body)
	})
	h.writePolicy(w, r, http.StatusCreated, policy, err, "identity:create_policy", identityPath+"/policies/")
}

func (h handler) updatePolicy(w http.ResponseWriter, r *http.Request) {
	token, body, ok := h.policyBody(w, r)
	if !ok {
		return
	}
	policy, err := h.service.UpdatePolicy(token, pathParam(r, "policyID"), plainMember(body), func() error {
		return legacyValidateObject(policyUpdateLegacySchema, body)
	})
	h.writePolicy(w, r, http.StatusOK, policy, err, "identity:update_policy", identityPath+"/policies/")
}

func (h handler) deletePolicy(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeletePolicy(authToken(r), pathParam(r, "policyID"))
	h.writeNoContent(w, r, err, "identity:delete_policy")
}

func (h handler) listPolicyEndpoints(w http.ResponseWriter, r *http.Request) {
	endpoints, err := h.service.ListPolicyEndpoints(authToken(r), pathParam(r, "policyID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_endpoints_for_policy", "Unable to list endpoints.")
		return
	}
	h.writeEndpointList(w, r, endpoints, false)
}

func (h handler) checkPolicyAssociation(w http.ResponseWriter, r *http.Request) {
	association := policyAssociation(r)
	err := h.service.CheckPolicyAssociation(authToken(r), association)
	h.writeNoContent(w, r, err, policyAssociationAction("check", association))
}

func (h handler) setPolicyAssociation(w http.ResponseWriter, r *http.Request) {
	association := policyAssociation(r)
	err := h.service.SetPolicyAssociation(authToken(r), association)
	h.writeNoContent(w, r, err, policyAssociationAction("create", association))
}

func (h handler) removePolicyAssociation(w http.ResponseWriter, r *http.Request) {
	association := policyAssociation(r)
	err := h.service.RemovePolicyAssociation(authToken(r), association)
	h.writeNoContent(w, r, err, policyAssociationAction("delete", association))
}

func (h handler) getEndpointPolicy(w http.ResponseWriter, r *http.Request) {
	policy, err := h.service.PolicyForEndpoint(authToken(r), pathParam(r, "endpointID"))
	h.writePolicy(w, r, http.StatusOK, policy, err, "identity:get_policy_for_endpoint", identityPath+"/endpoints/")
}

func (h handler) policyBody(w http.ResponseWriter, r *http.Request) (string, any, bool) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return "", nil, false
	}
	body, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return "", nil, false
	}
	policy, present := body.get("policy")
	if !present {
		policy = &object{values: map[string]any{}}
	}
	return token, policy, true
}

func (h handler) writePolicy(
	w http.ResponseWriter, r *http.Request, status int, policy domainidentity.Policy, err error, action, base string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the policy.")
		return
	}
	writeJSON(w, r, status, struct {
		Policy map[string]any `json:"policy"`
	}{Policy: h.policyEntry(r, policy, base)})
}

func (h handler) policyEntry(r *http.Request, policy domainidentity.Policy, base string) map[string]any {
	body := appidentity.PolicyTarget(policy)
	body["links"] = projectLinks{Self: h.endpointURL(r, base+policy.ID)}
	return body
}

func policyAssociation(r *http.Request) domainidentity.PolicyAssociation {
	return domainidentity.PolicyAssociation{
		PolicyID:   pathParam(r, "policyID"),
		EndpointID: pathParam(r, "endpointID"),
		ServiceID:  pathParam(r, "serviceID"),
		RegionID:   pathParam(r, "regionID"),
	}
}

func policyAssociationAction(operation string, association domainidentity.PolicyAssociation) string {
	switch {
	case association.EndpointID != "":
		return "identity:" + operation + "_policy_association_for_endpoint"
	case association.RegionID != "":
		return "identity:" + operation + "_policy_association_for_region_and_service"
	}
	return "identity:" + operation + "_policy_association_for_service"
}

func plainMember(value any) map[string]any {
	body, _ := plain(value).(map[string]any)
	return body
}

func legacyValidateObject(definition pyDict, instance any) error {
	body, isObject := instance.(*object)
	for _, keyword := range definition {
		switch keyword.key {
		case "type":
			if !isObject {
				return legacyFailure(pyRepr(pyValue(instance))+" is not of type 'object'", keyword.key, "",
					definition, instance)
			}
		case "properties":
			for _, property := range keyword.value.(pyDict) {
				value, present := body.get(property.key)
				if !present {
					continue
				}
				subschema := property.value.(pyDict)
				for _, check := range subschema {
					if message, failed := legacyKeyword(subschema, check, pyValue(value)); failed {
						return legacyFailure("Invalid input for field '"+property.key+"': "+message, check.key,
							property.key, subschema, value)
					}
				}
			}
		case "required":
			for _, name := range keyword.value.([]any) {
				if _, present := body.get(name.(string)); !present {
					return legacyFailure(pythonRepr(name)+" is a required property", keyword.key, "",
						definition, instance)
				}
			}
		case "minProperties":
			if int64(len(body.keys)) < keyword.value.(int64) {
				return legacyFailure(pyRepr(pyValue(instance))+" should be non-empty", keyword.key, "",
					definition, instance)
			}
		}
	}
	return nil
}

func legacyFailure(message, keyword, property string, subschema pyDict, instance any) error {
	schemaPath, instancePath := "schema", "instance"
	if property != "" {
		schemaPath += "['properties'][" + pythonRepr(property) + "]"
		instancePath += "[" + pythonRepr(property) + "]"
	}
	return appidentity.ValidationError{Message: message + "\n\nFailed validating " + pythonRepr(keyword) +
		" in " + schemaPath + ":\n    " + pformatIndented(subschema) + "\n\nOn " + instancePath + ":\n    " +
		pformatIndented(pyValue(instance))}
}

func pyValue(value any) any {
	switch typed := value.(type) {
	case *object:
		dict := make(pyDict, 0, len(typed.keys))
		for _, key := range typed.keys {
			dict = append(dict, pyItem{key: key, value: pyValue(typed.values[key])})
		}
		return dict
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = pyValue(item)
		}
		return items
	}
	return value
}
