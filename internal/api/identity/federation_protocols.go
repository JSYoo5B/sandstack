package identity

import (
	"net/http"

	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (h handler) listFederationProtocols(w http.ResponseWriter, r *http.Request) {
	protocols, err := h.service.ListProtocols(authToken(r), pathParam(r, "identityProviderID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_protocols", "Unable to list federation protocols.")
		return
	}
	bodies := make([]map[string]any, 0, len(protocols))
	for _, protocol := range protocols {
		bodies = append(bodies, h.federationProtocolBody(r, protocol, true))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Protocols []map[string]any `json:"protocols"`
		Links     projectListLinks `json:"links"`
	}{bodies, projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getFederationProtocol(w http.ResponseWriter, r *http.Request) {
	protocol, err := h.service.GetProtocol(authToken(r), pathParam(r, "identityProviderID"), pathParam(r, "protocolID"))
	h.writeFederationProtocol(w, r, http.StatusOK, protocol, err, "identity:get_protocol")
}

func (h handler) createFederationProtocol(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, federationProtocolCreateSchema)
	if !ok {
		return
	}
	protocol, err := h.service.CreateProtocol(token, pathParam(r, "identityProviderID"),
		pathParam(r, "protocolID"), member(body, "protocol"))
	h.writeFederationProtocol(w, r, http.StatusCreated, protocol, err, "identity:create_protocol")
}

func (h handler) updateFederationProtocol(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, federationProtocolUpdateSchema)
	if !ok {
		return
	}
	protocol, err := h.service.UpdateProtocol(token, pathParam(r, "identityProviderID"),
		pathParam(r, "protocolID"), member(body, "protocol"))
	h.writeFederationProtocol(w, r, http.StatusOK, protocol, err, "identity:update_protocol")
}

func (h handler) deleteFederationProtocol(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteProtocol(authToken(r), pathParam(r, "identityProviderID"), pathParam(r, "protocolID"))
	h.writeNoContent(w, r, err, "identity:delete_protocol")
}

func (h handler) writeFederationProtocol(
	w http.ResponseWriter, r *http.Request, status int, protocol domainidentity.FederationProtocol, err error, action string,
) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the federation protocol.")
		return
	}
	writeJSON(w, r, status, map[string]any{"protocol": h.federationProtocolBody(r, protocol, false)})
}

func (h handler) federationProtocolBody(
	r *http.Request, protocol domainidentity.FederationProtocol, full bool,
) map[string]any {
	// These are the source wrapper's URLs, including its unnested related link.
	body := map[string]any{
		"id": protocol.ID, "mapping_id": protocol.MappingID,
		"links": map[string]string{
			"self":              h.endpointURL(r, identityPath+"/protocols") + "/" + protocol.ID,
			"identity_provider": h.endpointURL(r, identityPath) + "/" + protocol.IdentityProviderID,
		},
	}
	if full {
		body["idp_id"] = protocol.IdentityProviderID
		body["remote_id_attribute"] = protocol.RemoteIDAttribute
	}
	return body
}
