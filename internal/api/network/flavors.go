package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const maxFlavorTextLength = 1024

type flavorBody struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     *string  `json:"description"`
	ServiceType     string   `json:"service_type"`
	Enabled         bool     `json:"enabled"`
	ServiceProfiles []string `json:"service_profiles"`
}

type serviceProfileBody struct {
	ID          string  `json:"id"`
	Description *string `json:"description"`
	Driver      string  `json:"driver"`
	Enabled     bool    `json:"enabled"`
	Metainfo    *string `json:"metainfo"`
}

type serviceProviderBody struct {
	ServiceType string `json:"service_type"`
	Name        string `json:"name"`
	Default     bool   `json:"default"`
}

func describeFlavor(flavor domain.Flavor) flavorBody {
	profiles := flavor.ProfileIDs
	if profiles == nil {
		profiles = []string{}
	}
	return flavorBody{
		ID: flavor.ID, Name: flavor.Name, Description: flavor.Description,
		ServiceType: flavor.ServiceType, Enabled: flavor.Enabled, ServiceProfiles: profiles,
	}
}

func describeServiceProfile(profile domain.ServiceProfile) serviceProfileBody {
	return serviceProfileBody{
		ID: profile.ID, Description: profile.Description, Driver: profile.Driver,
		Enabled: profile.Enabled, Metainfo: profile.Metainfo,
	}
}

func (h handler) registerFlavors(router chi.Router) {
	router.Get(Path+"/flavors", h.withProject(h.listFlavors))
	router.Post(Path+"/flavors", h.withProject(h.createFlavor))
	router.Get(Path+"/flavors/{flavorID}", h.withProject(h.showFlavor))
	router.Put(Path+"/flavors/{flavorID}", h.withProject(h.updateFlavor))
	router.Delete(Path+"/flavors/{flavorID}", h.withProject(h.deleteFlavor))
	router.Get(Path+"/flavors/{flavorID}/service_profiles", h.withProject(unservedFlavorList))
	router.Post(Path+"/flavors/{flavorID}/service_profiles", h.withProject(h.bindServiceProfile))
	router.Get(Path+"/flavors/{flavorID}/service_profiles/{profileID}", h.withProject(h.showFlavorBinding))
	router.Put(Path+"/flavors/{flavorID}/service_profiles/{profileID}", h.withProject(h.updateFlavorBinding))
	router.Delete(Path+"/flavors/{flavorID}/service_profiles/{profileID}", h.withProject(h.unbindServiceProfile))
	router.Get(Path+"/flavors/{flavorID}/next_providers", h.withProject(unservedFlavorList))
	router.Get(Path+"/service_profiles", h.withProject(h.listServiceProfiles))
	router.Post(Path+"/service_profiles", h.withProject(h.createServiceProfile))
	router.Get(Path+"/service_profiles/{profileID}", h.withProject(h.showServiceProfile))
	router.Put(Path+"/service_profiles/{profileID}", h.withProject(h.updateServiceProfile))
	router.Delete(Path+"/service_profiles/{profileID}", h.withProject(h.deleteServiceProfile))
	router.Get(Path+"/service-providers", h.withProject(h.listServiceProviders))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/flavors_db.py#L34-L225
func unservedFlavorList(w http.ResponseWriter, _ *http.Request, _ string) {
	writeFlavorError(w, app.ErrFlavorValueUnstorable)
}

func checkFlavorDescription(field string, value json.RawMessage) error {
	var text *string
	if json.Unmarshal(value, &text) != nil {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a valid string", pythonText(value)))
	}
	if text != nil && utf8.RuneCountInString(*text) > maxFlavorTextLength {
		return invalidAttribute(field, fmt.Sprintf("'%s' exceeds maximum length of %d", *text, maxFlavorTextLength))
	}
	return nil
}

func checkDriverAttribute(field string, value json.RawMessage) error {
	if isNull(value) {
		return invalidAttribute(field, "'None' is not a valid string")
	}
	return checkFlavorDescription(field, value)
}

func checkOptionalBooleanAttribute(field string, value json.RawMessage) error {
	if isNull(value) {
		return nil
	}
	if checkBooleanAttribute(field, value) != nil {
		return optionalBooleanError(pythonText(value))
	}
	return nil
}

func checkFlavorServiceType(_ string, value json.RawMessage) error {
	var serviceType string
	if json.Unmarshal(value, &serviceType) != nil || !app.ValidFlavorServiceType(serviceType) {
		return &resourceRequestError{
			kind: "InvalidServiceType", message: "Invalid service type: " + pythonText(value) + ".",
		}
	}
	return nil
}

func checkProfileList(field string, value json.RawMessage) error {
	var items []json.RawMessage
	if json.Unmarshal(value, &items) != nil || items == nil {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a list", pythonText(value)))
	}
	seen := map[string]bool{}
	var duplicates []string
	for _, item := range items {
		if err := checkUUIDAttribute(field, item); err != nil {
			return err
		}
		if text := pythonText(item); seen[text] {
			duplicates = append(duplicates, text)
		} else {
			seen[text] = true
		}
	}
	if len(duplicates) > 0 {
		return invalidAttribute(field, "Duplicate items in the list: '"+strings.Join(duplicates, ", ")+"'")
	}
	return nil
}

var flavorAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, check: checkNameStringAttribute},
		{name: "description", post: true, put: true, check: checkFlavorDescription},
		{name: "service_type", post: true, required: true, check: checkFlavorServiceType},
		{name: "service_profiles", post: true, put: true, check: checkProfileList},
		{name: "enabled", post: true, put: true, check: checkOptionalBooleanAttribute},
	},
)

var serviceProfileAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "description", post: true, put: true, check: checkFlavorDescription},
		{name: "driver", post: true, put: true, check: checkDriverAttribute},
		{name: "metainfo", post: true, put: true},
		{name: "enabled", post: true, put: true, check: checkOptionalBooleanAttribute},
	},
)

var flavorBindingAttributeSpecs = []attributeSpec{
	{name: "id", post: true, required: true, check: checkUUIDAttribute},
}

func readFlavorRequest(
	w http.ResponseWriter, r *http.Request, resource string, specs []attributeSpec, create bool,
) (map[string]json.RawMessage, bool) {
	data, ok := readCreateBody(w, r, resource)
	if !ok {
		return nil, false
	}
	return parseFlavorRequest(w, data, resource, specs, create)
}

func parseFlavorRequest(
	w http.ResponseWriter, data []byte, resource string, specs []attributeSpec, create bool,
) (map[string]json.RawMessage, bool) {
	if err := checkRequestAttributes(data, resource, specs, create); err != nil {
		if !writeRequestError(w, err) {
			writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		}
		return nil, false
	}
	envelope, err := readObject(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
		return nil, false
	}
	fields, err := readObject(envelope[resource])
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
		return nil, false
	}
	return fields, true
}

func flavorEnabled(fields map[string]json.RawMessage) (*bool, error) {
	value, found := fields["enabled"]
	if !found {
		return nil, nil
	}
	if isNull(value) {
		return nil, app.ErrFlavorValueUnstorable
	}
	return parseBooleanAttribute(value)
}

func flavorText(value json.RawMessage) *string {
	var text *string
	_ = json.Unmarshal(value, &text)
	return text
}

func flavorMetainfo(value json.RawMessage) (metainfo *string, blank, storable bool) {
	var decoded any
	if json.Unmarshal(value, &decoded) != nil {
		return nil, false, false
	}
	switch typed := decoded.(type) {
	case nil:
		return nil, true, true
	case string:
		return &typed, typed == "", true
	case map[string]any:
		text := pythonText(value)
		return &text, len(typed) == 0, false
	case []any:
		text := pythonText(value)
		return &text, len(typed) == 0, false
	}
	text := pythonText(value)
	return &text, falsyJSON(value), true
}

func (h handler) createFlavor(w http.ResponseWriter, r *http.Request, _ string) {
	fields, ok := readFlavorRequest(w, r, "flavor", flavorAttributeSpecs, true)
	if !ok {
		return
	}
	flavor := domain.Flavor{Enabled: true, Description: new(string)}
	_ = json.Unmarshal(fields["service_type"], &flavor.ServiceType)
	if value, found := fields["name"]; found {
		_ = json.Unmarshal(value, &flavor.Name)
	}
	if value, found := fields["description"]; found {
		flavor.Description = flavorText(value)
	}
	if !h.policyCaller(r).authorizeCreate(w, "create_flavor", nil, app.FlavorTarget()) {
		return
	}
	enabled, err := flavorEnabled(fields)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	if enabled != nil {
		flavor.Enabled = *enabled
	}
	created, err := h.service.CreateFlavor(flavor)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]flavorBody{"flavor": describeFlavor(created)})
}

func (h handler) showFlavor(w http.ResponseWriter, r *http.Request, _ string) {
	flavor, err := h.service.GetFlavor(pathParam(r, "flavorID"))
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_flavor", app.FlavorTarget()) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"flavor": selectFields(describeFlavor(flavor), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) updateFlavor(w http.ResponseWriter, r *http.Request, _ string) {
	fields, ok := readFlavorRequest(w, r, "flavor", flavorAttributeSpecs, false)
	if !ok {
		return
	}
	id := pathParam(r, "flavorID")
	if _, err := h.service.GetFlavor(id); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeChange(w, "update_flavor", "get_flavor", nil, app.FlavorTarget()) {
		return
	}
	var changes app.FlavorUpdate
	if value, found := fields["name"]; found {
		changes.Name = flavorText(value)
	}
	if value, found := fields["description"]; found {
		description := flavorText(value)
		changes.Description = &description
	}
	var err error
	if changes.Enabled, err = flavorEnabled(fields); err != nil {
		writeFlavorError(w, err)
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "flavors")
	if !ok {
		return
	}
	flavor, err := h.service.UpdateFlavor(id, changes, ifMatch)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]flavorBody{"flavor": describeFlavor(flavor)})
}

func (h handler) deleteFlavor(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	id := pathParam(r, "flavorID")
	if _, err := h.service.GetFlavor(id); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeChange(w, "delete_flavor", "get_flavor", nil, app.FlavorTarget()) {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "flavors")
	if !ok {
		return
	}
	if err := h.service.DeleteFlavor(id, ifMatch); err != nil {
		writeFlavorError(w, err)
		return
	}
	writeNoContent(w)
}

func (h handler) listFlavors(w http.ResponseWriter, r *http.Request, _ string) {
	query, options, ok := parseFlavorListQuery(w, r, "name", "description", "service_type", "enabled", "id")
	if !ok {
		return
	}
	enabled, err := parseOptionalBooleanFilters(query["enabled"])
	if err != nil {
		writeRequestError(w, err)
		return
	}
	page := h.service.ListFlavors(app.FlavorListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		ServiceTypes: query["service_type"], Enabled: enabled,
	}, options)
	flavors := []any{}
	if h.policyCaller(r).allowed("get_flavor", app.FlavorTarget()) {
		for _, flavor := range page.Items {
			flavors = append(flavors, selectFields(describeFlavor(flavor), requestedFields(query)))
		}
	}
	h.writeFlavorPage(w, r, "flavors", "/flavors", flavors, page.PageLinks)
}

func parseFlavorListQuery(
	w http.ResponseWriter, r *http.Request, sortKeys ...string,
) (url.Values, app.PageOptions, bool) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The list query is malformed.")
		return nil, app.PageOptions{}, false
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, sortKeys...) {
		return nil, app.PageOptions{}, false
	}
	options, ok := parseLegacyListOptions(w, query, sortKeys...)
	return query, options, ok
}

func (h handler) writeFlavorPage(
	w http.ResponseWriter, r *http.Request, collection, path string, items []any, links app.PageLinks,
) {
	response := map[string]any{collection: items}
	if pageLinks := h.pageLinks(r, Path+path, links); len(pageLinks) > 0 {
		response[collection+"_links"] = pageLinks
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) createServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	fields, ok := readFlavorRequest(w, r, "service_profile", serviceProfileAttributeSpecs, true)
	if !ok {
		return
	}
	if !h.policyCaller(r).authorizeCreate(w, "create_service_profile", nil, app.FlavorTarget()) {
		return
	}
	profile := domain.ServiceProfile{Enabled: true, Description: new(string), Metainfo: new(string)}
	if value, found := fields["description"]; found {
		profile.Description = flavorText(value)
	}
	if value, found := fields["driver"]; found {
		_ = json.Unmarshal(value, &profile.Driver)
	}
	var columns app.ProfileColumns
	if value, found := fields["metainfo"]; found {
		metainfo, blank, storable := flavorMetainfo(value)
		profile.Metainfo, columns.BlankMetainfo, columns.Unstorable = metainfo, blank, !storable
	}
	enabled, err := flavorEnabled(fields)
	switch {
	case err != nil:
		columns.Unstorable = true
	case enabled != nil:
		profile.Enabled = *enabled
	}
	created, err := h.service.CreateServiceProfile(profile, columns)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]serviceProfileBody{"service_profile": describeServiceProfile(created)})
}

func (h handler) showServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	profile, err := h.service.GetServiceProfile(pathParam(r, "profileID"))
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_service_profile", app.FlavorTarget()) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service_profile": selectFields(describeServiceProfile(profile), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) updateServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	fields, ok := readFlavorRequest(w, r, "service_profile", serviceProfileAttributeSpecs, false)
	if !ok {
		return
	}
	id := pathParam(r, "profileID")
	if _, err := h.service.GetServiceProfile(id); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeChange(
		w, "update_service_profile", "get_service_profile", nil, app.FlavorTarget(),
	) {
		return
	}
	var changes app.ServiceProfileUpdate
	if value, found := fields["description"]; found {
		description := flavorText(value)
		changes.Description = &description
	}
	if value, found := fields["driver"]; found {
		changes.Driver = flavorText(value)
	}
	if value, found := fields["metainfo"]; found {
		metainfo, _, storable := flavorMetainfo(value)
		changes.Metainfo, changes.Unstorable = &metainfo, !storable
	}
	var err error
	if changes.Enabled, err = flavorEnabled(fields); err != nil {
		changes.Unstorable = true
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "service_profiles")
	if !ok {
		return
	}
	profile, err := h.service.UpdateServiceProfile(id, changes, ifMatch)
	if err != nil {
		writeFlavorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]serviceProfileBody{"service_profile": describeServiceProfile(profile)})
}

func (h handler) deleteServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	id := pathParam(r, "profileID")
	if _, err := h.service.GetServiceProfile(id); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeChange(
		w, "delete_service_profile", "get_service_profile", nil, app.FlavorTarget(),
	) {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "service_profiles")
	if !ok {
		return
	}
	if err := h.service.DeleteServiceProfile(id, ifMatch); err != nil {
		writeFlavorError(w, err)
		return
	}
	writeNoContent(w)
}

func (h handler) listServiceProfiles(w http.ResponseWriter, r *http.Request, _ string) {
	query, options, ok := parseFlavorListQuery(w, r, "description", "driver", "metainfo", "enabled", "id")
	if !ok {
		return
	}
	enabled, err := parseOptionalBooleanFilters(query["enabled"])
	if err != nil {
		writeRequestError(w, err)
		return
	}
	page := h.service.ListServiceProfiles(app.ServiceProfileListFilter{
		IDs: query["id"], Descriptions: query["description"], Drivers: query["driver"],
		Metainfos: query["metainfo"], Enabled: enabled,
	}, options)
	profiles := []any{}
	if h.policyCaller(r).allowed("get_service_profile", app.FlavorTarget()) {
		for _, profile := range page.Items {
			profiles = append(profiles, selectFields(describeServiceProfile(profile), requestedFields(query)))
		}
	}
	h.writeFlavorPage(w, r, "service_profiles", "/service_profiles", profiles, page.PageLinks)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/flavors_db.py#L133-L167
// https://github.com/openstack/neutron/blob/93b49a8f/neutron/api/v2/base.py#L402-L436
func (h handler) bindServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "service_profile")
	if !ok {
		return
	}
	bodies, bulk, fault := splitBulkCreate(data, "service_profiles", "service_profile")
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	if !bulk {
		bodies = [][]byte{data}
	}
	profileIDs := make([]string, len(bodies))
	for i, body := range bodies {
		fields, ok := parseFlavorRequest(w, body, "service_profile", flavorBindingAttributeSpecs, true)
		if !ok {
			return
		}
		profileIDs[i] = pythonText(fields["id"])
	}
	if !h.policyCaller(r).authorizeCreate(w, "create_flavor_service_profile", nil, app.FlavorTarget()) {
		return
	}
	flavorID := pathParam(r, "flavorID")
	var created []map[string]string
	for _, profileID := range profileIDs {
		if err := h.service.BindServiceProfile(flavorID, profileID); err != nil {
			writeFlavorError(w, err)
			return
		}
		created = append(created, map[string]string{"id": flavorID})
	}
	if bulk {
		writeJSON(w, http.StatusCreated, map[string]any{"service_profiles": created})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"service_profile": created[0]})
}

func (h handler) showFlavorBinding(w http.ResponseWriter, r *http.Request, _ string) {
	if err := h.service.FlavorBinding(pathParam(r, "flavorID"), pathParam(r, "profileID")); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_flavor_service_profile", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]struct{}{"service_profile": {}})
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L633-L665
func (h handler) updateFlavorBinding(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "service_profile")
	if !ok {
		return
	}
	if _, ok := parseFlavorRequest(w, data, "service_profile", flavorBindingAttributeSpecs, false); !ok {
		return
	}
	if err := h.service.FlavorBinding(pathParam(r, "flavorID"), pathParam(r, "profileID")); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_flavor_service_profile", policy.Target{}) {
		return
	}
	writeFlavorError(w, app.ErrFlavorValueUnstorable)
}

func (h handler) unbindServiceProfile(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	flavorID, profileID := pathParam(r, "flavorID"), pathParam(r, "profileID")
	if err := h.service.FlavorBinding(flavorID, profileID); err != nil {
		writeFlavorError(w, err)
		return
	}
	if !h.policyCaller(r).authorizeChange(
		w, "delete_flavor_service_profile", "get_flavor_service_profile", nil, policy.Target{},
	) {
		return
	}
	w, ifMatch, ok := refuseRevisionMatch(w, r, "service_profiles")
	if !ok {
		return
	}
	if err := h.service.UnbindServiceProfile(flavorID, profileID, ifMatch); err != nil {
		writeFlavorError(w, err)
		return
	}
	writeNoContent(w)
}

// Neutron does not validate the filters of this list, and compares drivers.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/servicetype_db.py#L31-L32
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/provider_configuration.py#L253-L266
func (h handler) listServiceProviders(w http.ResponseWriter, r *http.Request, _ string) {
	query := webob.Query(r.URL.RawQuery)
	providers := []any{}
	if h.policyCaller(r).allowed("get_service_provider", policy.Target{}) {
		for _, provider := range h.service.ServiceProviders(
			query["service_type"], query["name"], query["driver"], query["default"]) {
			providers = append(providers, selectFields(serviceProviderBody{
				ServiceType: provider.ServiceType, Name: provider.Name, Default: provider.Default,
			}, requestedFields(query)))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"service_providers": providers})
}

func writeFlavorError(w http.ResponseWriter, err error) {
	if errors.Is(err, app.ErrServiceProfileEmpty) {
		writeError(w, http.StatusBadRequest, "ServiceProfileEmpty", "Service Profile needs either a driver or metainfo.")
		return
	}
	var refusal *app.FlavorError
	if !errors.As(err, &refusal) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return
	}
	status, kind, message := http.StatusNotFound, "", ""
	switch {
	case errors.Is(err, app.ErrFlavorNotFound):
		kind, message = "FlavorNotFound", fmt.Sprintf("Flavor %s could not be found.", refusal.FlavorID)
	case errors.Is(err, app.ErrServiceProfileNotFound):
		kind, message = "ServiceProfileNotFound",
			fmt.Sprintf("Service Profile %s could not be found.", refusal.ProfileID)
	case errors.Is(err, app.ErrDriverNotFound):
		kind, message = "ServiceProfileDriverNotFound",
			fmt.Sprintf("Service Profile driver %s could not be found.", refusal.Driver)
	case errors.Is(err, app.ErrFlavorBindingNotFound):
		kind, message = "FlavorServiceProfileBindingNotFound",
			fmt.Sprintf("Service Profile %s is not associated with flavor %s.", refusal.ProfileID, refusal.FlavorID)
	case errors.Is(err, app.ErrFlavorBindingExists):
		status, kind = http.StatusConflict, "FlavorServiceProfileBindingExists"
		message = fmt.Sprintf("Service Profile %s is already associated with flavor %s.",
			refusal.ProfileID, refusal.FlavorID)
	case errors.Is(err, app.ErrFlavorInUse):
		status, kind = http.StatusConflict, "FlavorInUse"
		message = fmt.Sprintf("Flavor %s is used by some service instance.", refusal.FlavorID)
	case errors.Is(err, app.ErrServiceProfileInUse):
		status, kind = http.StatusConflict, "ServiceProfileInUse"
		message = fmt.Sprintf("Service Profile %s is used by some service instance.", refusal.ProfileID)
	case errors.Is(err, app.ErrServiceProfileDisabled):
		status, kind, message = http.StatusServiceUnavailable, "ServiceProfileDisabled", "Service Profile is not enabled."
	}
	writeError(w, status, kind, message)
}
