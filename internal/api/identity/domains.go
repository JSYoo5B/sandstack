package identity

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type domainList struct {
	Domains []map[string]any `json:"domains"`
	Links   projectListLinks `json:"links"`
}

type domainResponse struct {
	Domain map[string]any `json:"domain"`
}

func (h handler) listTokenDomains(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	domains, err := h.service.ListTokenDomains(token)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_auth_domains", "Unable to list domains.")
		return
	}
	bodies := make([]map[string]any, 0, len(domains))
	for _, domain := range domains {
		bodies = append(bodies, h.domainBody(r, domain))
	}
	writeJSON(w, r, http.StatusOK, domainList{Domains: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) listTokenSystem(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	access, err := h.service.HasSystemAccess(token)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_auth_system", "Unable to list system scopes.")
		return
	}
	system := []systemScope{}
	if access {
		system = append(system, systemScope{All: true})
	}
	writeJSON(w, r, http.StatusOK, struct {
		System []systemScope `json:"system"`
		Links  catalogLinks  `json:"links"`
	}{System: system, Links: catalogLinks{Self: h.endpointURL(r, identityPath+"/auth/system")}})
}

func (h handler) getDomain(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	domain, err := h.service.GetDomain(token, pathParam(r, "domainID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_domain", "Unable to get the domain.")
		return
	}
	writeJSON(w, r, http.StatusOK, domainResponse{Domain: h.domainBody(r, domain)})
}

func (h handler) domainBody(r *http.Request, domain domainidentity.DomainRecord) map[string]any {
	body := appidentity.DomainTarget(domain)
	body["tags"] = []string{}
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/domains/"+domain.ID)}
	return body
}
