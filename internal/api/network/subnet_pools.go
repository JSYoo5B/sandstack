package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var subnetPoolCreateFields = []string{
	"id", "ip_version", "name", "description", "project_id", "tenant_id", "prefixes", "default_quota", "default_prefixlen",
	"min_prefixlen", "max_prefixlen", "is_default", "shared", "address_scope_id", "tags",
}

var subnetPoolUpdateFields = []string{
	"id", "name", "description", "project_id", "tenant_id", "prefixes", "default_quota", "ip_version",
	"default_prefixlen", "min_prefixlen", "max_prefixlen", "is_default", "shared", "address_scope_id",
}

type subnetPoolBody struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	ProjectID        string   `json:"project_id"`
	TenantID         string   `json:"tenant_id"`
	Prefixes         []string `json:"prefixes"`
	DefaultPrefixLen any      `json:"default_prefixlen"`
	MinPrefixLen     any      `json:"min_prefixlen"`
	MaxPrefixLen     any      `json:"max_prefixlen"`
	DefaultQuota     *int     `json:"default_quota"`
	IPVersion        int      `json:"ip_version"`
	Shared           bool     `json:"shared"`
	IsDefault        bool     `json:"is_default"`
	AddressScopeID   *string  `json:"address_scope_id"`
	Tags             []string `json:"tags"`
	standardAttributesBody
}

type subnetPoolResponse struct {
	SubnetPool subnetPoolBody `json:"subnetpool"`
}

func describeSubnetPool(pool domain.SubnetPool, numericLengths bool) subnetPoolBody {
	length := func(value int) any {
		if numericLengths {
			return value
		}
		return strconv.Itoa(value)
	}
	prefixes := make([]string, len(pool.Prefixes))
	for i, prefix := range pool.Prefixes {
		prefixes[i] = prefix.String()
	}
	var scope *string
	if pool.AddressScopeID != "" {
		scope = &pool.AddressScopeID
	}
	return subnetPoolBody{
		ID:                     pool.ID,
		Name:                   pool.Name,
		Description:            pool.Description,
		ProjectID:              pool.ProjectID,
		TenantID:               pool.ProjectID,
		Prefixes:               prefixes,
		DefaultPrefixLen:       length(pool.DefaultPrefixLen),
		MinPrefixLen:           length(pool.MinPrefixLen),
		MaxPrefixLen:           length(pool.MaxPrefixLen),
		DefaultQuota:           pool.DefaultQuota,
		IPVersion:              pool.IPVersion,
		Shared:                 pool.Shared,
		IsDefault:              pool.IsDefault,
		AddressScopeID:         scope,
		Tags:                   describeTags(pool.Tags),
		standardAttributesBody: describeStandardAttributes(pool.StandardAttributes),
	}
}

func (h handler) registerSubnetPools(router chi.Router) {
	router.Put(Path+"/subnetpools/{subnetPoolID}/onboard_network_subnets", h.withProject(h.onboardNetworkSubnets))
	router.Get(Path+"/subnetpools", h.withProject(h.listSubnetPools))
	router.Post(Path+"/subnetpools", h.withProject(h.createSubnetPool))
	router.Get(Path+"/subnetpools/{subnetPoolID}", h.withProject(h.showSubnetPool))
	router.Put(Path+"/subnetpools/{subnetPoolID}", h.withProject(h.updateSubnetPool))
	router.Delete(Path+"/subnetpools/{subnetPoolID}", h.withProject(h.deleteSubnetPool))
	router.Put(Path+"/subnetpools/{subnetPoolID}/add_prefixes",
		h.withProject(h.changeSubnetPoolPrefixes("add_prefixes")))
	router.Put(Path+"/subnetpools/{subnetPoolID}/remove_prefixes",
		h.withProject(h.changeSubnetPoolPrefixes("remove_prefixes")))
}

type subnetPoolCreateParams struct {
	request   app.SubnetPoolCreate
	ownership requestOwnership
	hasTags   bool
}

func parseCreateSubnetPool(data []byte) (subnetPoolCreateParams, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "subnetpool", subnetPoolCreateFields)
	if err != nil {
		return subnetPoolCreateParams{}, err
	}
	var params subnetPoolCreateParams
	if params.ownership, err = attributes.ownership(); err != nil {
		return subnetPoolCreateParams{}, err
	}
	if attributes.has("id") {
		return subnetPoolCreateParams{}, badResourceRequest("Attribute 'id' not allowed in POST")
	}
	if err := attributes.require("name", "prefixes"); err != nil {
		return subnetPoolCreateParams{}, err
	}
	if attributes.has("ip_version") {
		return subnetPoolCreateParams{}, badResourceRequest("Attribute 'ip_version' not allowed in POST")
	}
	request := &params.request
	var shared, isDefault *bool
	var scope *string
	for _, step := range []func() *resourceRequestError{
		func() *resourceRequestError { return attributes.string("name", &request.Name, true, 0) },
		func() (err *resourceRequestError) {
			request.Prefixes, err = attributes.subnetList("prefixes")
			return err
		},
		func() *resourceRequestError { return attributes.integer("default_quota", &request.DefaultQuota, true) },
		func() *resourceRequestError {
			return attributes.integer("default_prefixlen", &request.DefaultPrefixLen, true)
		},
		func() *resourceRequestError { return attributes.integer("min_prefixlen", &request.MinPrefixLen, true) },
		func() *resourceRequestError { return attributes.integer("max_prefixlen", &request.MaxPrefixLen, true) },
		func() *resourceRequestError { return attributes.boolean("is_default", &isDefault) },
		func() *resourceRequestError { return attributes.boolean("shared", &shared) },
		func() *resourceRequestError { return attributes.uuidOrNone("address_scope_id", &scope) },
	} {
		if err := step(); err != nil {
			return subnetPoolCreateParams{}, err
		}
	}
	if raw, found := attributes.fields["description"]; found {
		description, err := parseDescription(raw)
		if err != nil {
			return subnetPoolCreateParams{}, badResourceRequest("%s", err.Error())
		}
		request.Description = *description
	}
	if raw, found := attributes.fields["tags"]; found {
		tags, err := parseTagList(raw)
		if err != nil {
			return subnetPoolCreateParams{}, invalidAttribute("tags", err.Error())
		}
		request.Tags, params.hasTags = tags, true
	}
	request.Shared = shared != nil && *shared
	request.IsDefault = isDefault != nil && *isDefault
	if scope != nil {
		request.AddressScopeID = *scope
	}
	return params, nil
}

func parseUpdateSubnetPool(data []byte) (app.SubnetPoolUpdate, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "subnetpool", subnetPoolUpdateFields)
	if err != nil {
		return app.SubnetPoolUpdate{}, err
	}
	if err := attributes.rejectReadOnly("id", "tenant_id", "ip_version", "shared", "project_id"); err != nil {
		return app.SubnetPoolUpdate{}, err
	}
	var changes app.SubnetPoolUpdate
	if attributes.has("name") {
		changes.Name = new(string)
		if err := attributes.string("name", changes.Name, true, 0); err != nil {
			return app.SubnetPoolUpdate{}, err
		}
	}
	if attributes.has("prefixes") {
		if changes.Prefixes, err = attributes.subnetList("prefixes"); err != nil {
			return app.SubnetPoolUpdate{}, err
		}
	}
	for _, step := range []func() *resourceRequestError{
		func() *resourceRequestError { return attributes.integer("default_quota", &changes.DefaultQuota, true) },
		func() *resourceRequestError {
			return attributes.integer("default_prefixlen", &changes.DefaultPrefixLen, true)
		},
		func() *resourceRequestError { return attributes.integer("min_prefixlen", &changes.MinPrefixLen, true) },
		func() *resourceRequestError { return attributes.integer("max_prefixlen", &changes.MaxPrefixLen, true) },
		func() *resourceRequestError { return attributes.boolean("is_default", &changes.IsDefault) },
		func() *resourceRequestError {
			return attributes.uuidOrNone("address_scope_id", &changes.AddressScopeID)
		},
	} {
		if err := step(); err != nil {
			return app.SubnetPoolUpdate{}, err
		}
	}
	if raw, found := attributes.fields["description"]; found {
		description, err := parseDescription(raw)
		if err != nil {
			return app.SubnetPoolUpdate{}, badResourceRequest("%s", err.Error())
		}
		changes.Description = description
	}
	return changes, nil
}

type subnetPoolCreatePlan struct {
	params subnetPoolCreateParams
	owner  string
}

func (h handler) createSubnetPool(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[subnetPoolCreatePlan, domain.SubnetPool, subnetPoolBody]{
		label:      "subnetpool",
		resource:   "subnetpool",
		collection: "subnetpools",
		quota:      "subnetpool",
		owner:      func(plan subnetPoolCreatePlan) string { return plan.owner },
		plan: func(data []byte) (subnetPoolCreatePlan, bool) {
			if !h.checkCoreRequest(w, r, projectID, data, "subnetpool", subnetPoolAttributeSpecs, true) {
				return subnetPoolCreatePlan{}, false
			}
			params, requestErr := parseCreateSubnetPool(data)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return subnetPoolCreatePlan{}, false
			}
			owner, requestErr := caller.resourceOwner(projectID, params.ownership)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return subnetPoolCreatePlan{}, false
			}
			return subnetPoolCreatePlan{params: params, owner: owner}, true
		},
		authorize: func(plan subnetPoolCreatePlan) bool {
			var attributes []app.PolicyAttribute
			if plan.params.request.Shared {
				attributes = append(attributes, app.PolicyAttribute{Name: "shared"})
			}
			if plan.params.request.IsDefault {
				attributes = append(attributes, app.PolicyAttribute{Name: "is_default"})
			}
			if plan.params.hasTags {
				attributes = append(attributes, app.PolicyAttribute{Name: "tags"})
			}
			target := policy.Target{
				"project_id": plan.owner, "tenant_id": plan.owner,
				"shared": plan.params.request.Shared, "is_default": plan.params.request.IsDefault,
			}
			return caller.authorizeCreate(w, "create_subnetpool", attributes, target)
		},
		create: func(plan subnetPoolCreatePlan) (domain.SubnetPool, error) {
			return h.service.CreateSubnetPool(plan.owner, caller.appCaller(), plan.params.request)
		},
		createAll: func(plans []subnetPoolCreatePlan) ([]domain.SubnetPool, error) {
			items := make([]app.SubnetPoolBulkItem, len(plans))
			for i, plan := range plans {
				items[i] = app.SubnetPoolBulkItem{ProjectID: plan.owner, Caller: caller.appCaller(), Request: plan.params.request}
			}
			return h.service.CreateSubnetPools(items)
		},
		fail: func(_ subnetPoolCreatePlan, _ domain.SubnetPool, err error) {
			writeSubnetPoolError(w, "", err)
		},
		describe: func(_ subnetPoolCreatePlan, pool domain.SubnetPool) subnetPoolBody {
			pool.Shared = h.service.SubnetPoolShared(projectID, pool.ID)
			return describeSubnetPool(pool, false)
		},
	})
}

func (h handler) showSubnetPool(w http.ResponseWriter, r *http.Request, projectID string) {
	poolID := pathParam(r, "subnetPoolID")
	caller := h.policyCaller(r)
	target, found := h.service.SubnetPoolTarget(poolID)
	pool, err := h.service.GetSubnetPool(caller.acting(projectID, target, found), poolID)
	if err != nil {
		writeSubnetPoolError(w, poolID, err)
		return
	}
	if !caller.authorizeShow(w, "get_subnetpool", target) {
		return
	}
	pool.Shared = h.service.SubnetPoolShared(projectID, poolID)
	writeJSON(w, http.StatusOK, struct {
		SubnetPool any `json:"subnetpool"`
	}{SubnetPool: selectFields(describeSubnetPool(pool, false), requestedFields(r.URL.Query()))})
}

func (h handler) authorizeSubnetPoolChange(
	w http.ResponseWriter, r *http.Request, projectID, poolID, action string, attributes []app.PolicyAttribute,
) (string, policyCaller, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.SubnetPoolTarget(poolID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetSubnetPool(acting, poolID); err != nil {
		writeSubnetPoolError(w, poolID, err)
		return "", caller, false
	}
	if !caller.authorizeChange(w, action, "get_subnetpool", attributes, target) {
		return "", caller, false
	}
	return acting, caller, true
}

func (h handler) updateSubnetPool(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "subnetpool")
	if !ok {
		return
	}
	if !h.checkCoreRequest(w, r, projectID, data, "subnetpool", subnetPoolAttributeSpecs, false) {
		return
	}
	changes, requestErr := parseUpdateSubnetPool(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	var attributes []app.PolicyAttribute
	if changes.IsDefault != nil {
		attributes = append(attributes, app.PolicyAttribute{Name: "is_default"})
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	poolID := pathParam(r, "subnetPoolID")
	acting, caller, ok := h.authorizeSubnetPoolChange(w, r, projectID, poolID, "update_subnetpool", attributes)
	if !ok {
		return
	}
	pool, err := h.service.UpdateSubnetPool(acting, caller.appCaller(), poolID, changes, ifMatch)
	if err != nil {
		writeSubnetPoolError(w, poolID, err)
		return
	}
	pool.Shared = h.service.SubnetPoolShared(projectID, poolID)
	writeJSON(w, http.StatusOK, subnetPoolResponse{SubnetPool: describeSubnetPool(pool, true)})
}

func (h handler) deleteSubnetPool(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	poolID := pathParam(r, "subnetPoolID")
	acting, caller, ok := h.authorizeSubnetPoolChange(w, r, projectID, poolID, "delete_subnetpool", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteSubnetPool(acting, caller.appCaller(), poolID, ifMatch); err != nil {
		writeSubnetPoolError(w, poolID, err)
		return
	}
	writeNoContent(w)
}

func (h handler) changeSubnetPoolPrefixes(action string) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "subnetpool")
		if !ok {
			return
		}
		w, ifMatch, ok := constrainRevision(w, r)
		if !ok {
			return
		}
		poolID := pathParam(r, "subnetPoolID")
		caller := h.policyCaller(r)
		target, found := h.service.SubnetPoolTarget(poolID)
		acting := caller.acting(projectID, target, found)
		if _, err := h.service.GetSubnetPool(acting, poolID); err != nil {
			writeSubnetPoolError(w, poolID, err)
			return
		}
		if !caller.authorizeMemberAction(w, action, "get_subnetpool", target) {
			return
		}
		prefixes, requestErr := parsePrefixOperation(data)
		if requestErr != nil {
			writeResourceRequestError(w, requestErr)
			return
		}
		var changed []netip.Prefix
		var err error
		if action == "add_prefixes" {
			changed, err = h.service.AddSubnetPoolPrefixes(acting, caller.appCaller(), poolID, prefixes, ifMatch)
		} else {
			changed, err = h.service.RemoveSubnetPoolPrefixes(acting, caller.appCaller(), poolID, prefixes, ifMatch)
		}
		if err != nil {
			writeSubnetPoolError(w, poolID, err)
			return
		}
		response := struct {
			Prefixes []string `json:"prefixes"`
		}{Prefixes: make([]string, len(changed))}
		for i, prefix := range changed {
			response.Prefixes[i] = prefix.String()
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func parsePrefixOperation(data []byte) ([]netip.Prefix, *resourceRequestError) {
	invalid := badResourceRequest("Request body contains invalid data")
	var body map[string]json.RawMessage
	if json.Unmarshal(data, &body) != nil || body == nil {
		return nil, invalid
	}
	var items []json.RawMessage
	if json.Unmarshal(body["prefixes"], &items) != nil || len(items) == 0 {
		return nil, invalid
	}
	prefixes := make([]netip.Prefix, len(items))
	for i, item := range items {
		var text string
		if json.Unmarshal(item, &text) != nil {
			return nil, &resourceRequestError{kind: "AddrFormatError", message: "invalid IPNetwork " + pythonText(item)}
		}
		prefix, err := netip.ParsePrefix(text)
		if err != nil {
			return nil, &resourceRequestError{kind: "AddrFormatError", message: "invalid IPNetwork " + text}
		}
		prefixes[i] = prefix
	}
	return prefixes, nil
}

func (h handler) listSubnetPools(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The subnet pool list query is malformed.")
		return
	}
	filter := app.SubnetPoolListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		Revisions:  parseRevisionFilter(query),
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"], AddressScopeIDs: query["address_scope_id"],
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "revision_number", "name", "description", "project_id", "tenant_id",
		"address_scope_id", "ip_version", "shared", "is_default",
		"default_quota", "default_prefixlen", "min_prefixlen", "max_prefixlen", "tags", "tags-any", "not-tags", "not-tags-any") {
		return
	}
	for _, value := range query["ip_version"] {
		version, err := strconv.Atoi(value)
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidInput",
				fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", value))
			return
		}
		filter.IPVersions = append(filter.IPVersions, version)
	}
	for _, numeric := range []struct {
		field  string
		target *[]int
	}{
		{"default_quota", &filter.DefaultQuotas},
		{"default_prefixlen", &filter.DefaultLengths},
		{"min_prefixlen", &filter.MinLengths},
		{"max_prefixlen", &filter.MaxLengths},
	} {
		for _, value := range query[numeric.field] {
			encoded, _ := json.Marshal(value)
			number, valid := pythonInteger(encoded)
			if !valid {
				writeError(w, http.StatusBadRequest, "InvalidInput",
					fmt.Sprintf("Invalid input for operation: '%s' is not an integer.", value))
				return
			}
			*numeric.target = append(*numeric.target, number)
		}
	}
	filter.Shared, err = parseNativeBooleanFilters(query["shared"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	filter.IsDefault, err = parseNativeBooleanFilters(query["is_default"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	filter.Tags = parseTagFilter(query)
	options, ok := parseLegacyListOptions(w, query, subnetPoolSortKeys...)
	if !ok {
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page := h.service.ListSubnetPoolsPage(projectID, filter, options)
	var shown []string
	response := struct {
		SubnetPools []any      `json:"subnetpools"`
		Links       []pageLink `json:"subnetpools_links,omitempty"`
	}{SubnetPools: []any{}}
	for _, pool := range page.Items {
		target, _ := h.service.SubnetPoolTarget(pool.ID)
		if caller.allowed("get_subnetpool", target) {
			shown = append(shown, pool.ID)
			response.SubnetPools = append(response.SubnetPools, selectFields(describeSubnetPool(pool, false), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/subnetpools", shown)
	writeJSON(w, http.StatusOK, response)
}

func writeSubnetPoolError(w http.ResponseWriter, poolID string, err error) {
	var bounds *app.SubnetPoolBoundsError
	var association *app.SubnetPoolAssociationError
	var sharedScope *app.SubnetPoolSharedScopeUpdateError
	var unavailableScope *app.RBACScopeUnavailableError
	switch {
	case errors.Is(err, app.ErrSubnetPoolNotFound):
		writeError(w, http.StatusNotFound, "SubnetPoolNotFound", fmt.Sprintf("Subnet pool %s could not be found.", poolID))
	case errors.Is(err, app.ErrSubnetPoolCountOverQuota):
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['subnetpool'].")
	case errors.Is(err, app.ErrSubnetPoolEmptyPrefixes):
		writeError(w, http.StatusBadRequest, "EmptySubnetPoolPrefixList", "Empty subnet pool prefix list.")
	case errors.Is(err, app.ErrSubnetPoolPrefixVersionMismatch):
		writeError(w, http.StatusBadRequest, "PrefixVersionMismatch",
			"Cannot mix IPv4 and IPv6 prefixes in a subnet pool.")
	case errors.As(err, &bounds):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolPrefixBounds", fmt.Sprintf(
			"Illegal prefix bounds: %s=%d, %s=%d.",
			bounds.PrefixType, bounds.PrefixLen, bounds.BasePrefixType, bounds.BasePrefixLen))
	case errors.Is(err, app.ErrSubnetPoolDefaultExists):
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: A default subnetpool for this IP family has already been set. "+
				"Only one default may exist per IP family.")
	case errors.As(err, &association):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolIpVersionAssociationToAddressScope", fmt.Sprintf(
			"Illegal subnetpool association: subnetpool %s cannot associate with address scope %s "+
				"because subnetpool ip_version is not %d.",
			association.SubnetPoolID, association.AddressScopeID, association.IPVersion))
	case errors.As(err, &unavailableScope):
		writeRBACScopeUnavailable(w, unavailableScope.SubnetPoolID)
	case errors.As(err, &sharedScope):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolUpdate", fmt.Sprintf(
			"Illegal subnetpool update : subnetpool %s cannot be updated when associated with shared "+
				"address scope %s.", sharedScope.SubnetPoolID, sharedScope.AddressScopeID))
	case errors.Is(err, app.ErrSubnetPoolPrefixesNotSuperset):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolPrefixUpdate",
			"Illegal update to prefixes: Existing prefixes must be a subset of the new prefixes.")
	case errors.Is(err, app.ErrSubnetPoolPrefixesInUse):
		writeError(w, http.StatusBadRequest, "IllegalSubnetPoolPrefixUpdate",
			"Illegal update to prefixes: One or more the prefixes to be removed is in use by a subnet.")
	case errors.Is(err, app.ErrSubnetPoolInUse):
		writeError(w, http.StatusBadRequest, "SubnetPoolDeleteError",
			"Unable to delete subnet pool: Subnet pool has existing allocations.")
	default:
		writeAddressScopeAssociationError(w, err)
	}
}

func writeAddressScopeAssociationError(w http.ResponseWriter, err error) {
	var scope *app.AddressScopeLookupError
	switch {
	case errors.As(err, &scope):
		writeError(w, http.StatusNotFound, "AddressScopeNotFound",
			fmt.Sprintf("Address scope %s could not be found.", scope.AddressScopeID))
	case errors.Is(err, app.ErrAddressScopePrefixConflict):
		writeError(w, http.StatusConflict, "AddressScopePrefixConflict",
			"Failed to associate address scope: subnetpools within an address scope must have unique prefixes.")
	case errors.Is(err, app.ErrNetworkAddressScopeAffinity):
		writeError(w, http.StatusBadRequest, "NetworkAddressScopeAffinityError",
			"Subnets of the same address family hosted on the same network must all participate in the same "+
				"address scope.")
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
