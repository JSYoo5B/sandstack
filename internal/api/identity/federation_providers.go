package identity

import (
	"math/big"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const identityProvidersPath = identityPath + "/OS-FEDERATION/identity_providers"

func registerFederationProviders(router chi.Router, h handler) {
	getAndHead(router, identityProvidersPath, h.listIdentityProviders)
	member := router.With(rejectDecodedSlashes("identityProviderID"))
	memberPath := identityProvidersPath + "/{identityProviderID}"
	getAndHead(member, memberPath, h.getIdentityProvider)
	member.Put(memberPath, h.createIdentityProvider)
	member.Patch(memberPath, h.updateIdentityProvider)
	member.Delete(memberPath, h.deleteIdentityProvider)
	protocolsPath := memberPath + "/protocols"
	getAndHead(member, protocolsPath, h.listFederationProtocols)
	protocol := member.With(rejectDecodedSlashes("protocolID"))
	protocolPath := protocolsPath + "/{protocolID}"
	getAndHead(protocol, protocolPath, h.getFederationProtocol)
	protocol.Put(protocolPath, h.createFederationProtocol)
	protocol.Patch(protocolPath, h.updateFederationProtocol)
	protocol.Delete(protocolPath, h.deleteFederationProtocol)
}

func (h handler) listIdentityProviders(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := identityProviderQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	limit := registeredLimitRequestLimit(query)
	page, err := h.service.ListIdentityProvidersPage(token,
		appidentity.NewListFilters(query, appidentity.IdentityProviderListFilters...), limit)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_identity_providers", "Unable to list identity providers.")
		return
	}
	bodies := make([]identityProviderBody, 0, len(page.IdentityProviders))
	lastID := ""
	for _, provider := range page.IdentityProviders {
		provider := h.identityProviderBody(r, provider)
		provider.Links["protocols"] = provider.Links["self"] + "/protocols"
		bodies = append(bodies, provider)
		lastID = provider.ID
	}
	body := map[string]any{
		"identity_providers": bodies, "links": h.limitCollectionLinks(r, page.Truncated, lastID, limit),
	}
	if page.Truncated {
		body["truncated"] = true
	}
	writeJSON(w, r, http.StatusOK, body)
}

func (h handler) getIdentityProvider(w http.ResponseWriter, r *http.Request) {
	provider, err := h.service.GetIdentityProvider(authToken(r), pathParam(r, "identityProviderID"))
	h.writeIdentityProvider(w, r, http.StatusOK, provider, err, "identity:get_identity_provider")
}

func (h handler) createIdentityProvider(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBodyPreservingNumbers(w, r, identityProviderCreateSchema)
	if !ok {
		return
	}
	provider, err := h.service.CreateIdentityProvider(token, pathParam(r, "identityProviderID"), member(body, "identity_provider"))
	h.writeIdentityProvider(w, r, http.StatusCreated, provider, err, "identity:create_identity_provider")
}

func (h handler) updateIdentityProvider(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBodyPreservingNumbers(w, r, identityProviderUpdateSchema)
	if !ok {
		return
	}
	provider, err := h.service.UpdateIdentityProvider(token, pathParam(r, "identityProviderID"), member(body, "identity_provider"))
	h.writeIdentityProvider(w, r, http.StatusOK, provider, err, "identity:update_identity_provider")
}

func (h handler) deleteIdentityProvider(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteIdentityProvider(authToken(r), pathParam(r, "identityProviderID"))
	h.writeNoContent(w, r, err, "identity:delete_identity_provider")
}

type identityProviderBody struct {
	ID               string            `json:"id"`
	DomainID         string            `json:"domain_id"`
	Enabled          bool              `json:"enabled"`
	Description      *string           `json:"description"`
	RemoteIDs        []string          `json:"remote_ids"`
	AuthorizationTTL *big.Int          `json:"authorization_ttl"`
	Links            map[string]string `json:"links"`
}

func (h handler) identityProviderBody(r *http.Request, provider domainidentity.IdentityProvider) identityProviderBody {
	self := h.endpointURL(r, identityProvidersPath) + "/" + provider.ID
	remoteIDs := provider.RemoteIDs
	if remoteIDs == nil {
		remoteIDs = []string{}
	}
	return identityProviderBody{
		ID: provider.ID, DomainID: provider.DomainID, Enabled: provider.Enabled, Description: provider.Description,
		RemoteIDs: remoteIDs, AuthorizationTTL: provider.AuthorizationTTL,
		Links: map[string]string{"self": self},
	}
}

func (h handler) writeIdentityProvider(
	w http.ResponseWriter, r *http.Request, status int, provider domainidentity.IdentityProvider, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the identity provider.")
		return
	}
	writeJSON(w, r, status, map[string]any{"identity_provider": h.identityProviderBody(r, provider)})
}
