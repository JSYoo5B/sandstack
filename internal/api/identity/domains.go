package identity

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type domainList struct {
	Domains   []map[string]any `json:"domains"`
	Links     projectListLinks `json:"links"`
	Truncated bool             `json:"truncated,omitempty"`
}

type domainResponse struct {
	Domain map[string]any `json:"domain"`
}

func registerDomains(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	list := router.With(h.checkSubject(appidentity.SubjectUnlessDomainScoped))
	domainsPath := identityPath + "/domains"
	domainPath := domainsPath + "/{domainID}"
	getAndHead(list, domainsPath, h.listDomains)
	subject.Post(domainsPath, h.createDomain)
	getAndHead(router, domainPath, h.getDomain)
	subject.Patch(domainPath, h.updateDomain)
	subject.Delete(domainPath, h.deleteDomain)
}

func (h handler) listDomains(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	if detail, valid := domainListQuerySchema.validate(queryObject(query)); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	domains, page, err := h.service.ListDomains(token, domainFilter(query), pageRequest(query))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_domains", "Unable to list domains.")
		return
	}
	h.writeDomainList(w, r, domains, page)
}

func (h handler) createDomain(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, domainCreateSchema)
	if !ok {
		return
	}
	domain, err := h.service.CreateDomain(token, body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_domain", "Unable to create the domain.")
		return
	}
	writeJSON(w, r, http.StatusCreated, domainResponse{Domain: h.domainBody(r, domain)})
}

func (h handler) updateDomain(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, domainUpdateSchema)
	if !ok {
		return
	}
	domain, err := h.service.UpdateDomain(token, pathParam(r, "domainID"), body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:update_domain", "Unable to update the domain.")
		return
	}
	writeJSON(w, r, http.StatusOK, domainResponse{Domain: h.domainBody(r, domain)})
}

func (h handler) deleteDomain(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteDomain(authToken(r), pathParam(r, "domainID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_domain", "Unable to delete the domain.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func queryObject(query map[string][]string) *object {
	values := &object{values: map[string]any{}}
	for key, given := range query {
		values.keys = append(values.keys, key)
		values.values[key] = given[0]
	}
	slices.Sort(values.keys)
	return values
}

func domainFilter(query map[string][]string) appidentity.DomainFilter {
	filter := appidentity.DomainFilter{
		Names: query["name"], Enabled: query["enabled"], Inexact: appidentity.InexactListFilters(query, "enabled"),
	}
	for key, values := range query {
		comparator, inexact := strings.CutPrefix(key, "name__")
		if !inexact {
			continue
		}
		caseSensitive := !strings.HasPrefix(comparator, "i")
		if !caseSensitive {
			comparator = comparator[1:]
		}
		for _, value := range values {
			filter.NameMatches = append(filter.NameMatches, appidentity.DomainNameMatch{
				Comparator: comparator, Value: value, CaseSensitive: caseSensitive,
			})
		}
	}
	return filter
}

func (h handler) writeDomainList(
	w http.ResponseWriter, r *http.Request, domains []domainidentity.DomainRecord, page appidentity.ListPage,
) {
	bodies := make([]map[string]any, 0, len(domains))
	for _, domain := range domains {
		bodies = append(bodies, h.domainBody(r, domain))
	}
	lastID := ""
	if len(domains) > 0 {
		lastID = domains[len(domains)-1].ID
	}
	writeJSON(w, r, http.StatusOK, domainList{
		Domains: bodies, Links: h.pageLinks(r, lastID, page), Truncated: page.Truncated,
	})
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
	h.writeDomainList(w, r, domains, appidentity.ListPage{})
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
	body["tags"] = slices.Clone(domain.Tags)
	if domain.Tags == nil {
		body["tags"] = []string{}
	}
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/domains/"+domain.ID)}
	return body
}
