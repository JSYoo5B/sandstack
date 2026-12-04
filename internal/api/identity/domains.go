package identity

import (
	"net/http"

	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type domainBody struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Enabled     bool           `json:"enabled"`
	Tags        []string       `json:"tags"`
	Options     map[string]any `json:"options"`
	Links       projectLinks   `json:"links"`
}

type domainList struct {
	Domains []domainBody     `json:"domains"`
	Links   projectListLinks `json:"links"`
}

type domainResponse struct {
	Domain domainBody `json:"domain"`
}

func (h handler) listTokenDomains(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	domains, err := h.service.ListTokenDomains(token)
	if err != nil {
		h.writeReadError(w, r, err, "identity:get_auth_domains", "Unable to list domains.")
		return
	}
	bodies := make([]domainBody, 0, len(domains))
	for _, domain := range domains {
		bodies = append(bodies, h.domainBody(r, domain))
	}
	writeJSON(w, r, http.StatusOK, domainList{Domains: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) listTokenSystem(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireToken(w, r); !ok {
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		System []struct{}   `json:"system"`
		Links  catalogLinks `json:"links"`
	}{System: []struct{}{}, Links: catalogLinks{Self: h.requestURL(r)}})
}

func (h handler) getDomain(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	domain, err := h.service.GetDomain(token, pathParam(r, "domainID"))
	if err != nil {
		h.writeReadError(w, r, err, "identity:get_domain", "Unable to get the domain.")
		return
	}
	writeJSON(w, r, http.StatusOK, domainResponse{Domain: h.domainBody(r, domain)})
}

func (h handler) domainBody(r *http.Request, domain domainidentity.Domain) domainBody {
	return domainBody{
		ID:          domain.ID,
		Name:        domain.Name,
		Description: domain.Description,
		Enabled:     true,
		Tags:        []string{},
		Options:     map[string]any{},
		Links:       projectLinks{Self: h.endpointURL(r, identityPath+"/domains/"+domain.ID)},
	}
}
