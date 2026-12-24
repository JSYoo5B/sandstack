package identity

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	trustMinimumUses  = 1.0
	trustMinimumCount = 0.0

	trustRoleSelectorSchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "id", schema: idStringSchema},
			{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}},
		},
		minProperties:        1,
		maxProperties:        1,
		additionalProperties: &closed,
	}

	trustCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "trust", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "trustor_user_id", schema: schema{types: []string{"string"}}},
				{name: "trustee_user_id", schema: schema{types: []string{"string"}}},
				{name: "impersonation", schema: schema{types: []string{"boolean"}}},
				{name: "project_id", schema: schema{types: []string{"string", "null"}}},
				{name: "remaining_uses", schema: schema{types: []string{"integer", "null"}, minimum: &trustMinimumUses}},
				{name: "expires_at", schema: schema{types: []string{"null", "string"}}},
				{name: "allow_redelegation", schema: schema{types: []string{"boolean", "null"}}},
				{name: "redelegation_count", schema: schema{
					types: []string{"integer", "null"}, minimum: &trustMinimumCount,
				}},
				{name: "redelegated_trust_id", schema: schema{types: []string{"string", "null"}}},
				{name: "roles", schema: schema{types: []string{"array"}, items: &trustRoleSelectorSchema}},
			},
			required: []string{"trustor_user_id", "trustee_user_id", "impersonation"},
		}}},
		required:             []string{"trust"},
		additionalProperties: &closed,
		additionalFirst:      true,
	}
)

func registerTrusts(router chi.Router, h handler) {
	trustsPath := identityPath + "/OS-TRUST/trusts"
	trustPath := trustsPath + "/{trustID}"
	router.Post(trustsPath, h.createTrust)
	getAndHead(router, trustsPath, h.listTrusts)
	getAndHead(router, trustPath, h.getTrust)
	router.Delete(trustPath, h.deleteTrust)
	getAndHead(router, trustPath+"/roles", h.listTrustRoles)
	getAndHead(router, trustPath+"/roles/{roleID}", h.getTrustRole)
}

func (h handler) createTrust(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, trustCreateSchema)
	if !ok {
		return
	}
	trust, err := h.service.CreateTrust(token, body)
	if err != nil {
		h.writeTrustError(w, r, err, "identity:create_trust")
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]any{"trust": h.trustDetail(r, trust)})
}

func (h handler) listTrusts(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if query.Get("trustor_user_id") == "" && query.Get("trustee_user_id") == "" &&
		!h.acceptSubject(w, r, appidentity.SubjectAlways) {
		return
	}
	trusts, err := h.service.ListTrusts(token, appidentity.TrustFilter{
		Present:       len(query) > 0,
		TrustorUserID: query.Get("trustor_user_id"),
		TrusteeUserID: query.Get("trustee_user_id"),
	})
	if err != nil {
		h.writeTrustError(w, r, err, "identity:list_trusts")
		return
	}
	bodies := make([]map[string]any, 0, len(trusts))
	for _, trust := range trusts {
		bodies = append(bodies, h.trustBody(r, trust))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Trusts []map[string]any `json:"trusts"`
		Links  projectListLinks `json:"links"`
	}{Trusts: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getTrust(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	trust, err := h.service.GetTrust(token, pathParam(r, "trustID"))
	if err != nil {
		h.writeTrustError(w, r, err, "identity:get_trust")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"trust": h.trustDetail(r, trust)})
}

func (h handler) deleteTrust(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteTrust(token, pathParam(r, "trustID")); err != nil {
		h.writeTrustError(w, r, err, "identity:delete_trust")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) listTrustRoles(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	trustID := pathParam(r, "trustID")
	roles, err := h.service.ListTrustRoles(token, trustID)
	if err != nil {
		h.writeTrustError(w, r, err, "identity:list_roles_for_trust")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"roles": h.trustRoleBodies(r, roles),
		"links": h.trustRolesLinks(r, trustID),
	})
}

func (h handler) getTrustRole(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	role, err := h.service.GetTrustRole(token, pathParam(r, "trustID"), pathParam(r, "roleID"))
	if err != nil {
		h.writeTrustError(w, r, err, "identity:get_role_for_trust")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"role": h.roleBody(r, role)})
}

func (h handler) writeTrustError(w http.ResponseWriter, r *http.Request, err error, action string) {
	var unknownRole appidentity.UnknownRoleError
	if errors.As(err, &unknownRole) {
		h.writeError(w, r, http.StatusNotFound, "Role "+unknownRole.Name+" is not defined")
		return
	}
	h.writeServiceError(w, r, err, action, "Unable to process the trust.")
}

func (h handler) trustBody(r *http.Request, trust domainidentity.TrustRecord) map[string]any {
	body := appidentity.TrustTarget(trust)
	delete(body, "roles")
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/OS-TRUST/trusts/"+trust.ID)}
	return body
}

func (h handler) trustDetail(r *http.Request, trust appidentity.Trust) map[string]any {
	body := h.trustBody(r, trust.TrustRecord)
	body["roles"] = h.trustRoleBodies(r, trust.Roles)
	body["roles_links"] = h.trustRolesLinks(r, trust.ID)
	return body
}

func (h handler) trustRoleBodies(r *http.Request, roles []domainidentity.RoleRecord) []map[string]any {
	bodies := make([]map[string]any, 0, len(roles))
	for _, role := range roles {
		bodies = append(bodies, h.roleBody(r, role))
	}
	return bodies
}

func (h handler) trustRolesLinks(r *http.Request, trustID string) projectListLinks {
	return projectListLinks{Self: h.endpointURL(r, identityPath+"/"+trustID+"/roles")}
}
