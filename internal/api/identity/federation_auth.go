package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

const federationAuthPath = identityPath + "/auth/OS-FEDERATION"

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/federation/schema.py#L32-L53
var (
	samlIdentifierSchema = pyDict{
		{"type", "object"},
		{"properties", pyDict{{"id", stringSchema}}},
		{"required", []any{"id"}},
		{"additionalProperties", false},
	}
	samlAssertionSchema = pyDict{
		{"type", "object"},
		{"properties", pyDict{
			{"identity", pyDict{
				{"type", "object"},
				{"properties", pyDict{{"token", samlIdentifierSchema}, {"methods", pyDict{{"type", "array"}}}}},
				{"required", []any{"token"}},
				{"additionalProperties", false},
			}},
			{"scope", pyDict{
				{"type", "object"},
				{"properties", pyDict{{"service_provider", samlIdentifierSchema}}},
				{"required", []any{"service_provider"}},
				{"additionalProperties", false},
			}},
		}},
		{"required", []any{"identity", "scope"}},
		{"additionalProperties", false},
	}
)

func registerFederationAuth(router chi.Router, h handler) {
	router.Post(federationAuthPath+"/saml2", h.createSAMLAssertion)
	router.Post(federationAuthPath+"/saml2/ecp", h.createSAMLAssertion)
	refusePostOnlyRead(router, federationAuthPath+"/saml2")
	refusePostOnlyRead(router, federationAuthPath+"/saml2/ecp")
	websso := federationAuthPath + "/websso/{protocolID}"
	getAndHead(router, websso, h.refuseWebSSO)
	router.Post(websso, h.refuseWebSSO)
	providerWebSSO := federationAuthPath + "/identity_providers/{identityProviderID}/protocols/{protocolID}/websso"
	getAndHead(router, providerWebSSO, h.refuseProviderWebSSO)
	router.Post(providerWebSSO, h.refuseProviderWebSSO)
}

func (h handler) createSAMLAssertion(w http.ResponseWriter, r *http.Request) {
	body, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return
	}
	auth, _ := body.get("auth")
	if err := validateDraft(samlAssertionSchema, orderedInstance(auth)); err != nil {
		h.writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	values := plain(auth).(map[string]any)
	providerID := member(member(values, "scope"), "service_provider")["id"].(string)
	tokenID := member(member(values, "identity"), "token")["id"].(string)
	if err := h.service.CheckSAMLAssertion(providerID, tokenID); err != nil {
		h.writeTokenError(w, r, "", err)
		return
	}
	h.writeError(w, r, http.StatusInternalServerError, unexpectedMessage)
}

func (h handler) refuseWebSSO(w http.ResponseWriter, r *http.Request) {
	h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
}

func (h handler) refuseProviderWebSSO(w http.ResponseWriter, r *http.Request) {
	if requestQuery(r).Get("origin") == "" {
		h.writeError(w, r, http.StatusBadRequest, "Request must have an origin query parameter")
		return
	}
	h.refuseWebSSO(w, r)
}
