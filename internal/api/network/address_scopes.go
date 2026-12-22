package network

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var addressScopeFields = []string{"id", "name", "project_id", "tenant_id", "shared", "ip_version"}

type addressScopeBody struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ProjectID string `json:"project_id"`
	TenantID  string `json:"tenant_id"`
	Shared    bool   `json:"shared"`
	IPVersion int    `json:"ip_version"`
}

type addressScopeResponse struct {
	AddressScope addressScopeBody `json:"address_scope"`
}

func describeAddressScope(scope domain.AddressScope) addressScopeBody {
	return addressScopeBody{
		ID: scope.ID, Name: scope.Name, ProjectID: scope.ProjectID, TenantID: scope.ProjectID,
		Shared: scope.Shared, IPVersion: scope.IPVersion,
	}
}

func (h handler) registerAddressScopes(router chi.Router) {
	router.Get(Path+"/address-scopes", h.withProject(h.listAddressScopes))
	router.Post(Path+"/address-scopes", h.withProject(h.createAddressScope))
	router.Get(Path+"/address-scopes/{addressScopeID}", h.withProject(withFieldsQuery(h.showAddressScope)))
	router.Put(Path+"/address-scopes/{addressScopeID}", h.withProject(h.updateAddressScope))
	router.Delete(Path+"/address-scopes/{addressScopeID}", h.withProject(h.deleteAddressScope))
}

func parseCreateAddressScope(data []byte) (app.AddressScopeCreate, requestOwnership, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "address_scope", addressScopeFields)
	if err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	ownership, err := attributes.ownership()
	if err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	if attributes.has("id") {
		return app.AddressScopeCreate{}, requestOwnership{}, badResourceRequest("Attribute 'id' not allowed in POST")
	}
	if err := attributes.require("ip_version"); err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	var request app.AddressScopeCreate
	if err := attributes.string("name", &request.Name, false, maxResourceNameLength); err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	var shared *bool
	if err := attributes.boolean("shared", &shared); err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	var version *int
	if err := attributes.integer("ip_version", &version, false); err != nil {
		return app.AddressScopeCreate{}, requestOwnership{}, err
	}
	if *version != 4 && *version != 6 {
		return app.AddressScopeCreate{}, requestOwnership{},
			invalidAttribute("ip_version", fmt.Sprintf("%d is not in valid_values", *version))
	}
	request.Shared = shared != nil && *shared
	request.IPVersion = *version
	return request, ownership, nil
}

func parseUpdateAddressScope(data []byte) (app.AddressScopeUpdate, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "address_scope", addressScopeFields)
	if err != nil {
		return app.AddressScopeUpdate{}, err
	}
	if err := attributes.rejectReadOnly("id", "tenant_id", "ip_version", "project_id"); err != nil {
		return app.AddressScopeUpdate{}, err
	}
	var changes app.AddressScopeUpdate
	if attributes.has("name") {
		changes.Name = new(string)
		if err := attributes.string("name", changes.Name, false, maxResourceNameLength); err != nil {
			return app.AddressScopeUpdate{}, err
		}
	}
	if err := attributes.boolean("shared", &changes.Shared); err != nil {
		return app.AddressScopeUpdate{}, err
	}
	return changes, nil
}

type addressScopeCreatePlan struct {
	request app.AddressScopeCreate
	owner   string
}

func (h handler) createAddressScope(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[addressScopeCreatePlan, domain.AddressScope, addressScopeBody]{
		label:      "address scope",
		resource:   "address_scope",
		collection: "address_scopes",
		plan: func(data []byte) (addressScopeCreatePlan, bool) {
			request, ownership, requestErr := parseCreateAddressScope(data)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return addressScopeCreatePlan{}, false
			}
			owner, requestErr := caller.resourceOwner(projectID, ownership)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return addressScopeCreatePlan{}, false
			}
			return addressScopeCreatePlan{request: request, owner: owner}, true
		},
		authorize: func(plan addressScopeCreatePlan) bool {
			var attributes []app.PolicyAttribute
			if plan.request.Shared {
				attributes = append(attributes, app.PolicyAttribute{Name: "shared"})
			}
			target := policy.Target{"project_id": plan.owner, "tenant_id": plan.owner, "shared": plan.request.Shared}
			return caller.authorizeCreate(w, "create_address_scope", attributes, target)
		},
		create: func(plan addressScopeCreatePlan) (domain.AddressScope, error) {
			return h.service.CreateAddressScope(plan.owner, plan.request)
		},
		createAll: func(plans []addressScopeCreatePlan) ([]domain.AddressScope, error) {
			items := make([]app.AddressScopeBulkItem, len(plans))
			for i, plan := range plans {
				items[i] = app.AddressScopeBulkItem{ProjectID: plan.owner, Request: plan.request}
			}
			return h.service.CreateAddressScopes(items)
		},
		fail: func(_ addressScopeCreatePlan, _ domain.AddressScope, err error) {
			writeAddressScopeError(w, "", err)
		},
		describe: func(_ addressScopeCreatePlan, scope domain.AddressScope) addressScopeBody {
			scope.Shared = h.service.AddressScopeShared(projectID, scope.ID)
			return describeAddressScope(scope)
		},
	})
}

func (h handler) showAddressScope(w http.ResponseWriter, r *http.Request, projectID string) {
	scopeID := pathParam(r, "addressScopeID")
	caller := h.policyCaller(r)
	target, found := h.service.AddressScopeTarget(scopeID)
	scope, err := h.service.GetAddressScope(caller.acting(projectID, target, found), scopeID)
	if err != nil {
		writeAddressScopeError(w, scopeID, err)
		return
	}
	if !caller.authorizeShow(w, "get_address_scope", target) {
		return
	}
	scope.Shared = h.service.AddressScopeShared(projectID, scopeID)
	writeJSON(w, http.StatusOK, struct {
		AddressScope any `json:"address_scope"`
	}{AddressScope: selectFields(describeAddressScope(scope), requestedFields(r.URL.Query()))})
}

func (h handler) authorizeAddressScopeChange(
	w http.ResponseWriter, r *http.Request, projectID, scopeID, action string, attributes []app.PolicyAttribute,
) (string, policyCaller, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.AddressScopeTarget(scopeID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetAddressScope(acting, scopeID); err != nil {
		writeAddressScopeError(w, scopeID, err)
		return "", caller, false
	}
	if !caller.authorizeChange(w, action, "get_address_scope", attributes, target) {
		return "", caller, false
	}
	return acting, caller, true
}

func (h handler) updateAddressScope(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "address scope")
	if !ok {
		return
	}
	changes, requestErr := parseUpdateAddressScope(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	var attributes []app.PolicyAttribute
	if changes.Shared != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: "shared"})
	}
	scopeID := pathParam(r, "addressScopeID")
	acting, caller, ok := h.authorizeAddressScopeChange(w, r, projectID, scopeID, "update_address_scope", attributes)
	if !ok {
		return
	}
	scope, err := h.service.UpdateAddressScope(acting, caller.appCaller(), scopeID, changes)
	if err != nil {
		writeAddressScopeError(w, scopeID, err)
		return
	}
	scope.Shared = h.service.AddressScopeShared(projectID, scopeID)
	writeJSON(w, http.StatusOK, addressScopeResponse{AddressScope: describeAddressScope(scope)})
}

func (h handler) deleteAddressScope(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	scopeID := pathParam(r, "addressScopeID")
	acting, caller, ok := h.authorizeAddressScopeChange(w, r, projectID, scopeID, "delete_address_scope", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteAddressScope(acting, caller.appCaller(), scopeID); err != nil {
		writeAddressScopeError(w, scopeID, err)
		return
	}
	writeNoContent(w)
}

func (h handler) listAddressScopes(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The address scope list query is malformed.")
		return
	}
	filter := app.AddressScopeListFilter{
		IDs: query["id"], Names: query["name"], ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"],
	}
	for field, values := range query {
		switch field {
		case "id", "name", "project_id", "tenant_id", "limit", "marker", "page_reverse", "sort_key", "sort_dir", "fields":
		case "ip_version":
			for _, value := range values {
				version, err := strconv.Atoi(value)
				if err != nil {
					writeError(w, http.StatusBadRequest, "InvalidInput",
						fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", value))
					return
				}
				filter.IPVersions = append(filter.IPVersions, version)
			}
		case "shared":
			states, ok := parseBooleanFilters(values)
			if !ok {
				writeError(w, http.StatusBadRequest, "InvalidInput",
					"The address scope list shared filter requires a boolean.")
				return
			}
			filter.Shared = states
		default:
			writeError(w, http.StatusBadRequest, "BadRequest",
				"Address scope lists accept only id, name, project_id, tenant_id, ip_version, shared, limit, "+
					"marker, page_reverse, and fields query parameters.")
			return
		}
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, addressScopeSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page := h.service.ListAddressScopesPage(projectID, filter, options)
	response := struct {
		AddressScopes []any      `json:"address_scopes"`
		Links         []pageLink `json:"address_scopes_links,omitempty"`
	}{AddressScopes: []any{}, Links: h.pageLinks(r, Path+"/address-scopes", page.PageLinks)}
	for _, scope := range page.Items {
		target, _ := h.service.AddressScopeTarget(scope.ID)
		if caller.allowed("get_address_scope", target) {
			response.AddressScopes = append(response.AddressScopes, selectFields(describeAddressScope(scope), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func writeAddressScopeError(w http.ResponseWriter, scopeID string, err error) {
	switch {
	case errors.Is(err, app.ErrAddressScopeNotFound):
		writeError(w, http.StatusNotFound, "AddressScopeNotFound",
			fmt.Sprintf("Address scope %s could not be found.", scopeID))
	case errors.Is(err, app.ErrAddressScopeInUse):
		writeError(w, http.StatusConflict, "AddressScopeInUse", fmt.Sprintf(
			"Unable to complete operation on address scope %s. There are one or more subnet pools in use on "+
				"the address scope.", scopeID))
	case errors.Is(err, app.ErrAddressScopeUnshare):
		writeError(w, http.StatusBadRequest, "AddressScopeUpdateError", fmt.Sprintf(
			"Unable to update address scope %s : Shared address scope can't be unshared.", scopeID))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
