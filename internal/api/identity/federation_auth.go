package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

const federationAuthPath = identityPath + "/auth/OS-FEDERATION"

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249, keystone/federation/schema.py.
var (
	samlIdentifierSchema = schema{
		types:      []string{"object"},
		properties: []property{{name: "id", schema: schema{types: []string{"string"}}}},
		required:   []string{"id"}, additionalProperties: &closed,
	}
	samlAssertionSchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "identity", schema: schema{
				types: []string{"object"},
				properties: []property{
					{name: "token", schema: samlIdentifierSchema},
					{name: "methods", schema: schema{types: []string{"array"}}},
				},
				required: []string{"token"}, additionalProperties: &closed,
			}},
			{name: "scope", schema: schema{
				types:      []string{"object"},
				properties: []property{{name: "service_provider", schema: samlIdentifierSchema}},
				required:   []string{"service_provider"}, additionalProperties: &closed,
			}},
		},
		required: []string{"identity", "scope"}, additionalProperties: &closed,
	}
)

// Keystone without a federation proxy finds no assertion to sign in with, and
// without an identity provider signing key it cannot issue one.
func registerFederationAuth(router chi.Router, h handler) {
	router.Post(federationAuthPath+"/saml2", h.createSAMLAssertion)
	router.Post(federationAuthPath+"/saml2/ecp", h.createSAMLAssertion)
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
	if detail, valid := samlAssertionSchema.validate(auth); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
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
	if r.URL.Query().Get("origin") == "" {
		h.writeError(w, r, http.StatusBadRequest, "Request must have an origin query parameter")
		return
	}
	h.refuseWebSSO(w, r)
}
