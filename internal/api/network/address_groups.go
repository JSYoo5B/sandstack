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
)

const maxAddressGroupDescriptionLength = 1024

var addressGroupFields = []string{"id", "name", "description", "project_id", "tenant_id", "addresses", "shared"}

type addressGroupBody struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ProjectID   string   `json:"project_id"`
	TenantID    string   `json:"tenant_id"`
	Addresses   []string `json:"addresses"`
	standardAttributesBody
}

type addressGroupResponse struct {
	AddressGroup addressGroupBody `json:"address_group"`
}

func describeAddressGroup(group domain.AddressGroup) addressGroupBody {
	addresses := group.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	return addressGroupBody{
		ID: group.ID, Name: group.Name, Description: group.Description,
		ProjectID: group.ProjectID, TenantID: group.ProjectID, Addresses: addresses,
		standardAttributesBody: describeStandardAttributes(group.StandardAttributes),
	}
}

func (h handler) registerAddressGroups(router chi.Router) {
	router.Get(Path+"/address-groups", h.withProject(h.listAddressGroups))
	router.Post(Path+"/address-groups", h.withProject(h.createAddressGroup))
	router.Get(Path+"/address-groups/{addressGroupID}", h.withProject(withFieldsQuery(h.showAddressGroup)))
	router.Put(Path+"/address-groups/{addressGroupID}", h.withProject(h.updateAddressGroup))
	router.Delete(Path+"/address-groups/{addressGroupID}", h.withProject(h.deleteAddressGroup))
	router.Put(Path+"/address-groups/{addressGroupID}/add_addresses",
		h.withProject(h.changeGroupAddresses("add_addresses", h.service.AddGroupAddresses)))
	router.Put(Path+"/address-groups/{addressGroupID}/remove_addresses",
		h.withProject(h.changeGroupAddresses("remove_addresses", h.service.RemoveGroupAddresses)))
}

func (a resourceAttributes) longDescription(target *string) *resourceRequestError {
	raw, found := a.fields["description"]
	if !found {
		return nil
	}
	if !decodeCreateField(raw, target) {
		return invalidAttribute("description", fmt.Sprintf("'%s' is not a valid string", pythonText(raw)))
	}
	if utf8.RuneCountInString(*target) > maxAddressGroupDescriptionLength {
		return invalidAttribute("description",
			fmt.Sprintf("'%s' exceeds maximum length of %d", *target, maxAddressGroupDescriptionLength))
	}
	return nil
}

func parseCreateAddressGroup(data []byte) (app.AddressGroupCreate, requestOwnership, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "address_group", addressGroupFields)
	if err != nil {
		return app.AddressGroupCreate{}, requestOwnership{}, err
	}
	ownership, err := attributes.ownership()
	if err != nil {
		return app.AddressGroupCreate{}, requestOwnership{}, err
	}
	for _, field := range []string{"id", "shared"} {
		if attributes.has(field) {
			return app.AddressGroupCreate{}, requestOwnership{},
				badResourceRequest("Attribute '%s' not allowed in POST", field)
		}
	}
	var request app.AddressGroupCreate
	if err := attributes.string("name", &request.Name, false, maxResourceNameLength); err != nil {
		return app.AddressGroupCreate{}, requestOwnership{}, err
	}
	if err := attributes.longDescription(&request.Description); err != nil {
		return app.AddressGroupCreate{}, requestOwnership{}, err
	}
	if raw, found := attributes.fields["addresses"]; found && strings.TrimSpace(string(raw)) != "null" {
		prefixes, err := attributes.subnetList("addresses")
		if err != nil {
			return app.AddressGroupCreate{}, requestOwnership{}, err
		}
		for _, prefix := range prefixes {
			request.Addresses = append(request.Addresses, prefix.Masked().String())
		}
	}
	return request, ownership, nil
}

func parseUpdateAddressGroup(data []byte) (app.AddressGroupUpdate, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "address_group", addressGroupFields)
	if err != nil {
		return app.AddressGroupUpdate{}, err
	}
	if attributes.has("tenant_id") {
		attributes.fields["project_id"] = attributes.fields["tenant_id"]
	}
	if err := attributes.rejectReadOnly("id", "project_id", "addresses", "shared"); err != nil {
		return app.AddressGroupUpdate{}, err
	}
	var changes app.AddressGroupUpdate
	if attributes.has("name") {
		changes.Name = new(string)
		if err := attributes.string("name", changes.Name, false, maxResourceNameLength); err != nil {
			return app.AddressGroupUpdate{}, err
		}
	}
	if attributes.has("description") {
		changes.Description = new(string)
		if err := attributes.longDescription(changes.Description); err != nil {
			return app.AddressGroupUpdate{}, err
		}
	}
	return changes, nil
}

type addressGroupCreatePlan struct {
	request app.AddressGroupCreate
	owner   string
}

func (h handler) createAddressGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[addressGroupCreatePlan, domain.AddressGroup, addressGroupBody]{
		label:      "address group",
		resource:   "address_group",
		collection: "address_groups",
		plan: func(data []byte) (addressGroupCreatePlan, bool) {
			request, ownership, requestErr := parseCreateAddressGroup(data)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return addressGroupCreatePlan{}, false
			}
			owner, requestErr := caller.resourceOwner(projectID, ownership)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return addressGroupCreatePlan{}, false
			}
			return addressGroupCreatePlan{request: request, owner: owner}, true
		},
		authorize: func(plan addressGroupCreatePlan) bool {
			target := policy.Target{"project_id": plan.owner, "tenant_id": plan.owner}
			return caller.authorizeCreate(w, "create_address_group", nil, target)
		},
		create: func(plan addressGroupCreatePlan) (domain.AddressGroup, error) {
			return h.service.CreateAddressGroup(plan.owner, plan.request)
		},
		createAll: func(plans []addressGroupCreatePlan) ([]domain.AddressGroup, error) {
			items := make([]app.AddressGroupBulkItem, len(plans))
			for i, plan := range plans {
				items[i] = app.AddressGroupBulkItem{ProjectID: plan.owner, Request: plan.request}
			}
			return h.service.CreateAddressGroups(items)
		},
		fail: func(_ addressGroupCreatePlan, _ domain.AddressGroup, err error) {
			writeAddressGroupError(w, "", err)
		},
		describe: func(_ addressGroupCreatePlan, group domain.AddressGroup) addressGroupBody {
			return describeAddressGroup(group)
		},
	})
}

func (h handler) showAddressGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	groupID := pathParam(r, "addressGroupID")
	caller := h.policyCaller(r)
	target, found := h.service.AddressGroupTarget(projectID, groupID)
	group, err := h.service.GetAddressGroup(caller.acting(projectID, target, found), groupID)
	if err != nil {
		writeAddressGroupError(w, groupID, err)
		return
	}
	if !caller.authorizeShow(w, "get_address_group", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		AddressGroup any `json:"address_group"`
	}{AddressGroup: selectFields(describeAddressGroup(group), requestedFields(r.URL.Query()))})
}

func (h handler) authorizeAddressGroupChange(
	w http.ResponseWriter, r *http.Request, projectID, groupID, action string,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.AddressGroupTarget(projectID, groupID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetAddressGroup(acting, groupID); err != nil {
		writeAddressGroupError(w, groupID, err)
		return "", false
	}
	return acting, caller.authorizeChange(w, action, "get_address_group", nil, target)
}

func (h handler) updateAddressGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "address group")
	if !ok {
		return
	}
	changes, requestErr := parseUpdateAddressGroup(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	groupID := pathParam(r, "addressGroupID")
	acting, ok := h.authorizeAddressGroupChange(w, r, projectID, groupID, "update_address_group")
	if !ok {
		return
	}
	group, err := h.service.UpdateAddressGroup(acting, groupID, changes)
	if err != nil {
		writeAddressGroupError(w, groupID, err)
		return
	}
	writeJSON(w, http.StatusOK, addressGroupResponse{AddressGroup: describeAddressGroup(group)})
}

func (h handler) deleteAddressGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	groupID := pathParam(r, "addressGroupID")
	acting, ok := h.authorizeAddressGroupChange(w, r, projectID, groupID, "delete_address_group")
	if !ok {
		return
	}
	if err := h.service.DeleteAddressGroup(acting, groupID); err != nil {
		writeAddressGroupError(w, groupID, err)
		return
	}
	writeNoContent(w)
}

// Neutron hands a member action body to the plugin without attribute validation,
// so a missing body or addresses list fails there with a generic 500.
func (h handler) changeGroupAddresses(
	action string, change func(string, string, []string) (domain.AddressGroup, error),
) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readCreateBody(w, r, "address group")
		if !ok {
			return
		}
		if len(data) == 0 {
			writeAddressGroupError(w, "", errMalformedAddresses)
			return
		}
		body, err := readUniqueObject(data)
		if err != nil {
			writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
			return
		}
		groupID := pathParam(r, "addressGroupID")
		caller := h.policyCaller(r)
		target, found := h.service.AddressGroupTarget(projectID, groupID)
		acting := caller.acting(projectID, target, found)
		if _, err := h.service.GetAddressGroup(acting, groupID); err != nil {
			writeAddressGroupError(w, groupID, err)
			return
		}
		if !caller.authorizeMemberAction(w, action, "get_address_group", target) {
			return
		}
		var items []json.RawMessage
		if json.Unmarshal(body["addresses"], &items) != nil || items == nil {
			writeAddressGroupError(w, groupID, errMalformedAddresses)
			return
		}
		addresses, requestErr := parseGroupAddresses(items)
		if requestErr != nil {
			writeResourceRequestError(w, requestErr)
			return
		}
		group, err := change(acting, groupID, addresses)
		if err != nil {
			writeAddressGroupError(w, groupID, err)
			return
		}
		writeJSON(w, http.StatusOK, addressGroupResponse{AddressGroup: describeAddressGroup(group)})
	}
}

var errMalformedAddresses = errors.New("malformed address group action body")

func parseGroupAddresses(items []json.RawMessage) ([]string, *resourceRequestError) {
	addresses := make([]string, 0, len(items))
	for _, item := range items {
		var text string
		invalid := &resourceRequestError{kind: "AddrFormatError", message: "invalid IPNetwork " + pythonText(item)}
		if json.Unmarshal(item, &text) != nil || text == "" {
			return nil, invalid
		}
		prefix, err := parseRemoteIPFilter(text)
		if err != nil {
			return nil, invalid
		}
		if address := prefix.Masked().String(); !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

func (h handler) listAddressGroups(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The address group list query is malformed.")
		return
	}
	var invalid []string
	for _, key := range orderedQueryKeys(r.URL.RawQuery) {
		switch key {
		case "id", "name", "description", "project_id", "tenant_id",
			"limit", "marker", "page_reverse", "sort_key", "sort_dir", "fields":
		default:
			invalid = append(invalid, key)
		}
	}
	if len(invalid) > 0 {
		encoded, _ := json.Marshal(invalid)
		writeError(w, http.StatusBadRequest, "HTTPBadRequest",
			pythonRepr(encoded)+" is invalid attribute for filtering")
		return
	}
	order, err := parseAddressGroupListOrder(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	page := h.service.ListAddressGroupsPage(projectID, app.AddressGroupListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"], AllProjects: caller.global,
	}, order, options)
	response := struct {
		AddressGroups []any      `json:"address_groups"`
		Links         []pageLink `json:"address_groups_links,omitempty"`
	}{AddressGroups: []any{}, Links: h.pageLinks(r, Path+"/address-groups", page.PageLinks)}
	for _, group := range page.Items {
		target, _ := h.service.AddressGroupTarget(projectID, group.ID)
		if caller.allowed("get_address_group", target) {
			response.AddressGroups = append(response.AddressGroups, selectFields(describeAddressGroup(group), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func parseAddressGroupListOrder(query url.Values) (app.AddressGroupListOrder, error) {
	empty := func(value string) bool { return value == "" }
	keys := slices.DeleteFunc(slices.Clone(query["sort_key"]), empty)
	directions := slices.DeleteFunc(slices.Clone(query["sort_dir"]), empty)
	if len(keys) == 0 && len(directions) == 0 {
		return app.AddressGroupOrderID, nil
	}
	if len(keys) == 1 && keys[0] == "name" && len(directions) == 1 {
		switch directions[0] {
		case "asc":
			return app.AddressGroupOrderNameAscending, nil
		case "desc":
			return app.AddressGroupOrderNameDescending, nil
		}
	}
	return app.AddressGroupOrderID,
		errors.New("Address group name sorting requires sort_key=name and sort_dir=asc or desc.")
}

func writeAddressGroupError(w http.ResponseWriter, groupID string, err error) {
	var exist *app.AddressesExistError
	var missing *app.AddressesMissingError
	switch {
	case errors.Is(err, app.ErrAddressGroupNotFound):
		writeError(w, http.StatusNotFound, "AddressGroupNotFound",
			fmt.Sprintf("Address group %s could not be found.", groupID))
	case errors.Is(err, app.ErrAddressGroupInUse):
		writeError(w, http.StatusConflict, "AddressGroupInUse", fmt.Sprintf(
			"Address group %s is in use on one or more security group rules.", groupID))
	case errors.As(err, &exist):
		writeError(w, http.StatusBadRequest, "AddressesAlreadyExist", fmt.Sprintf(
			"Addresses %s already exist in the address group %s.", pythonStringList(exist.Addresses), groupID))
	case errors.As(err, &missing):
		writeError(w, http.StatusNotFound, "AddressesNotFound", fmt.Sprintf(
			"Addresses %s not found in the address group %s.", pythonStringList(missing.Addresses), groupID))
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
