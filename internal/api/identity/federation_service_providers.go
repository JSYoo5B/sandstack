package identity

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const federationServiceProvidersPath = identityPath + "/OS-FEDERATION/service_providers"

func registerFederationServiceProviders(router chi.Router, h handler) {
	getAndHead(router, federationServiceProvidersPath, h.listFederationServiceProviders)
	member := router.With(rejectDecodedSlashes("serviceProviderID"))
	path := federationServiceProvidersPath + "/{serviceProviderID}"
	getAndHead(member, path, h.getFederationServiceProvider)
	member.Put(path, h.createFederationServiceProvider)
	member.Patch(path, h.updateFederationServiceProvider)
	member.Delete(path, h.deleteFederationServiceProvider)
}

func (h handler) listFederationServiceProviders(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	// Both Federation provider collections declare the same id/enabled query schema.
	if detail, valid := identityProviderQuerySchema.validate(firstValues(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	limit := registeredLimitRequestLimit(query)
	page, err := h.service.ListServiceProvidersPage(token,
		appidentity.NewListFilters(query, appidentity.ServiceProviderListFilters...), limit)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_service_providers", "Unable to list service providers.")
		return
	}
	bodies := make([]federationServiceProviderBody, 0, len(page.ServiceProviders))
	lastID := ""
	for _, provider := range page.ServiceProviders {
		bodies = append(bodies, h.federationServiceProviderBody(r, provider))
		lastID = provider.ID
	}
	body := map[string]any{
		"service_providers": bodies, "links": h.limitCollectionLinks(r, page.Truncated, lastID, limit),
	}
	if page.Truncated {
		body["truncated"] = true
	}
	writeJSON(w, r, http.StatusOK, body)
}

func (h handler) getFederationServiceProvider(w http.ResponseWriter, r *http.Request) {
	provider, err := h.service.GetServiceProvider(authToken(r), pathParam(r, "serviceProviderID"))
	h.writeFederationServiceProvider(w, r, http.StatusOK, provider, err, "identity:get_service_provider")
}

func (h handler) createFederationServiceProvider(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, federationServiceProviderCreateSchema)
	if !ok {
		return
	}
	provider, err := h.service.CreateServiceProvider(token, pathParam(r, "serviceProviderID"), member(body, "service_provider"))
	h.writeFederationServiceProvider(w, r, http.StatusCreated, provider, err, "identity:create_service_provider")
}

func (h handler) updateFederationServiceProvider(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, federationServiceProviderUpdateSchema)
	if !ok {
		return
	}
	provider, err := h.service.UpdateServiceProvider(token, pathParam(r, "serviceProviderID"), member(body, "service_provider"))
	h.writeFederationServiceProvider(w, r, http.StatusOK, provider, err, "identity:update_service_provider")
}

func (h handler) deleteFederationServiceProvider(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteServiceProvider(authToken(r), pathParam(r, "serviceProviderID"))
	h.writeNoContent(w, r, err, "identity:delete_service_provider")
}

type federationServiceProviderBody struct {
	ID               string            `json:"id"`
	AuthURL          string            `json:"auth_url"`
	SPURL            string            `json:"sp_url"`
	Enabled          bool              `json:"enabled"`
	Description      *string           `json:"description"`
	RelayStatePrefix string            `json:"relay_state_prefix"`
	Links            map[string]string `json:"links"`
}

func (h handler) federationServiceProviderBody(r *http.Request, provider domainidentity.ServiceProvider) federationServiceProviderBody {
	return federationServiceProviderBody{
		ID: provider.ID, AuthURL: provider.AuthURL, SPURL: provider.SPURL,
		Enabled: provider.Enabled, Description: provider.Description, RelayStatePrefix: provider.RelayStatePrefix,
		Links: map[string]string{"self": h.endpointURL(r, federationServiceProvidersPath) + "/" + provider.ID},
	}
}

func (h handler) writeFederationServiceProvider(
	w http.ResponseWriter, r *http.Request, status int, provider domainidentity.ServiceProvider, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the service provider.")
		return
	}
	writeJSON(w, r, status, map[string]any{"service_provider": h.federationServiceProviderBody(r, provider)})
}
