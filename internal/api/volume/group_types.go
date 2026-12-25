package volume

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	groupTypesPath = projectPath + "/group_types"
	groupTypePath  = groupTypesPath + "/{groupTypeID}"
	groupSpecsPath = groupTypePath + "/group_specs"
	groupSpecPath  = groupSpecsPath + "/{specKey}"
)

var groupTypeAttributes = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "name", "description", "is_public",
}

type groupTypeBody struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description *string             `json:"description"`
	IsPublic    bool                `json:"is_public"`
	Specs       *map[string]*string `json:"group_specs,omitempty"`
}

type groupTypesResponse struct {
	GroupTypes []groupTypeBody `json:"group_types"`
	Links      []volumeLink    `json:"group_type_links,omitempty"`
}

func (h handler) registerGroupTypeRoutes(router chi.Router) {
	router.Get(groupTypesPath, h.withProject(fromVersion(3, 11, h.listGroupTypes)))
	router.Post(groupTypesPath, h.withProject(h.changeGroupType(
		groupTypeCreateSchema, "group:group_types:create", h.createGroupType)))
	router.Get(groupTypePath, h.withProject(fromVersion(3, 11, h.showGroupType)))
	router.Put(groupTypePath, h.withProject(h.changeGroupType(
		groupTypeUpdateSchema, "group:group_types:update", h.updateGroupType)))
	router.Delete(groupTypePath, h.withProject(fromVersion(3, 11,
		h.asGroupTypeAdmin("group:group_types:delete", h.deleteGroupType))))
	router.Get(groupSpecsPath, h.withProject(fromVersion(3, 11,
		h.asGroupTypeAdmin("group:group_types_specs:get_all", h.listGroupSpecs))))
	router.Post(groupSpecsPath, h.withProject(h.changeGroupType(
		groupSpecsCreateSchema, "group:group_types_specs:create", h.createGroupSpecs)))
	router.Get(groupSpecPath, h.withProject(fromVersion(3, 11,
		h.asGroupTypeAdmin("group:group_types_specs:get", h.showGroupSpec))))
	router.Put(groupSpecPath, h.withProject(h.changeGroupType(
		groupSpecUpdateSchema, "group:group_types_specs:update", h.updateGroupSpec)))
	router.Delete(groupSpecPath, h.withProject(fromVersion(3, 11,
		h.asGroupTypeAdmin("group:group_types_specs:delete", h.deleteGroupSpec))))
}

func (h handler) asGroupTypeAdmin(rule string, next func(http.ResponseWriter, *http.Request)) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if h.authorize(w, r, projectID, rule) {
			next(w, r)
		}
	}
}

func (h handler) changeGroupType(
	schema jsonSchema, rule string, next func(http.ResponseWriter, *http.Request, *jsonValue),
) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		body, ok := checkGroupBody(w, r, 3, 11, schema)
		if ok && h.authorize(w, r, projectID, rule) {
			next(w, r, body)
		}
	}
}

func (h handler) createGroupType(w http.ResponseWriter, r *http.Request, body *jsonValue) {
	fields := body.fields["group_type"].fields
	public := true
	if value, present := fields["is_public"]; present {
		public, _ = parseCinderBoolean(value.raw)
	}
	var description domain.NullableText
	if value, present := fields["description"]; present && value.kind == kindString {
		description = domain.NullableText{Value: value.text, Valid: true}
	}
	groupType, err := h.service.CreateGroupType(
		fields["name"].text, description, public, specValues(fields["group_specs"]))
	if err != nil {
		writeGroupTypeError(w, err)
		return
	}
	h.writeGroupType(w, r, http.StatusAccepted, groupType)
}

func (h handler) updateGroupType(w http.ResponseWriter, r *http.Request, body *jsonValue) {
	fields := body.fields["group_type"].fields
	changes := app.GroupTypeChanges{}
	if value, present := fields["name"]; present && value.kind == kindString {
		changes.Name = &value.text
	}
	if value, present := fields["description"]; present && value.kind == kindString {
		changes.Description = &value.text
	}
	if value, present := fields["is_public"]; present {
		public, _ := parseCinderBoolean(value.raw)
		changes.Public = &public
	}
	if changes.Name != nil && *changes.Name != "" && pythontext.TrimSpace(*changes.Name) == "" {
		writeFault(w, http.StatusBadRequest, "badRequest", "Group type name can not be empty.")
		return
	}
	if changes.Name == nil && changes.Description == nil && changes.Public == nil {
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Specify group type name, description or a combination thereof.")
		return
	}
	groupType, err := h.service.UpdateGroupType(pathParam(r, "groupTypeID"), changes)
	if err != nil {
		writeGroupTypeError(w, err)
		return
	}
	h.writeGroupType(w, r, http.StatusOK, groupType)
}

func (h handler) deleteGroupType(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteGroupType(pathParam(r, "groupTypeID")); err != nil {
		writeGroupTypeError(w, err)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func (h handler) listGroupSpecs(w http.ResponseWriter, r *http.Request) {
	groupType, err := h.service.GetGroupType(true, pathParam(r, "groupTypeID"))
	if err != nil {
		writeGroupTypeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]map[string]*string{"group_specs": describeSpecs(groupType.Specs)})
}

func (h handler) createGroupSpecs(w http.ResponseWriter, r *http.Request, body *jsonValue) {
	specs := specValues(body.fields["group_specs"])
	if err := h.service.SetGroupTypeSpecs(pathParam(r, "groupTypeID"), specs); err != nil {
		writeGroupTypeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]map[string]*string{"group_specs": describeSpecs(specs)})
}

func (h handler) showGroupSpec(w http.ResponseWriter, r *http.Request) {
	id, key := pathParam(r, "groupTypeID"), pathParam(r, "specKey")
	groupType, err := h.service.GetGroupType(true, id)
	if err != nil {
		writeGroupTypeError(w, err)
		return
	}
	value, ok := describeSpecs(groupType.Specs)[key]
	if !ok {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Group Type "+id+" has no extra spec with key "+key+".")
		return
	}
	writeJSON(w, http.StatusOK, map[string]*string{key: value})
}

func (h handler) updateGroupSpec(w http.ResponseWriter, r *http.Request, body *jsonValue) {
	id, key := pathParam(r, "groupTypeID"), pathParam(r, "specKey")
	if _, err := h.service.GetGroupType(true, id); err != nil {
		writeGroupTypeError(w, err)
		return
	}
	if _, present := body.fields[key]; !present {
		writeFault(w, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
		return
	}
	specs := specValues(body)
	if err := h.service.SetGroupTypeSpecs(id, specs); err != nil {
		writeGroupTypeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, describeSpecs(specs))
}

func (h handler) deleteGroupSpec(w http.ResponseWriter, r *http.Request) {
	id, key := pathParam(r, "groupTypeID"), pathParam(r, "specKey")
	err := h.service.DeleteGroupTypeSpec(id, key)
	switch {
	case errors.Is(err, app.ErrGroupTypeSpecNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Group Type "+id+" has no specs with key "+key+".")
	case err != nil:
		writeGroupTypeError(w, err)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func specValues(value *jsonValue) map[string]domain.NullableText {
	specs := map[string]domain.NullableText{}
	if value == nil {
		return specs
	}
	for key, field := range value.fields {
		specs[key] = domain.NullableText{Value: field.text, Valid: field.kind == kindString}
	}
	return specs
}

func describeSpecs(specs map[string]domain.NullableText) map[string]*string {
	described := make(map[string]*string, len(specs))
	for key, value := range specs {
		described[key] = describeNullableText(value)
	}
	return described
}

func writeGroupTypeError(w http.ResponseWriter, err error) {
	var missing app.GroupTypeNotFoundError
	var exists app.GroupTypeExistsError
	var refusal app.GroupRefusalError
	switch {
	case errors.As(err, &missing):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Group type "+missing.Selector+" could not be found.")
	case errors.As(err, &exists):
		writeFault(w, http.StatusConflict, "conflictingRequest", exists.Error())
	case errors.As(err, &refusal):
		writeFault(w, http.StatusBadRequest, "badRequest", refusal.Message)
	default:
		writeConsistencyGroupServerError(w)
	}
}

func (h handler) listGroupTypes(w http.ResponseWriter, r *http.Request, projectID string) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	params := orderedQuery(r.URL.RawQuery)
	admin := h.isAdmin(r)
	public, invalid := publicFilter(params)
	page, fault := groupTypePage(params, h.service.ListGroupTypes(admin, public))
	if fault == nil && admin && invalid != nil {
		fault = invalid
	}
	if fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	response := groupTypesResponse{GroupTypes: make([]groupTypeBody, len(page.types))}
	for i, groupType := range page.types {
		response.GroupTypes[i] = h.describeGroupType(r, groupType)
	}
	if len(page.types) > 0 && page.limited {
		query, err := webob.ParseQuery(r.URL.RawQuery)
		if err == nil {
			response.Links = h.detailListLinks(r, query, Path+projectLinkPath(r)+"/group_types",
				page.types[len(page.types)-1].ID)
		}
	}
	writeJSON(w, http.StatusOK, response)
}

type groupTypeListPage struct {
	types   []domain.GroupType
	limited bool
}

func groupTypePage(params []queryParam, types []domain.GroupType) (groupTypeListPage, *messageFault) {
	limit := maxDetailPageLimit
	if text, ok := messageQueryParam(params, "limit"); ok {
		canonical, valid := integers.Parse(text)
		if !valid {
			return groupTypeListPage{}, badMessageQuery("limit param must be an integer")
		}
		if strings.HasPrefix(canonical, "-") {
			return groupTypeListPage{}, badMessageQuery("limit param must be positive")
		}
		if value, err := strconv.Atoi(canonical); err == nil && value < limit {
			limit = value
		}
	}
	offset := 0
	if text, ok := messageQueryParam(params, "offset"); ok {
		var err error
		if offset, err = parseVolumeListOffset(text); err != nil {
			return groupTypeListPage{}, badMessageQuery(err.Error())
		}
	}
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return groupTypeListPage{}, fault
	}
	if fault := checkSortDirections(sortDirs); fault != nil {
		return groupTypeListPage{}, fault
	}
	if fault := checkSortKeys(sortKeys, groupTypeAttributes); fault != nil {
		return groupTypeListPage{}, fault
	}
	sortGroupTypes(types, sortKeys, sortDirs)
	if marker, ok := messageQueryParam(params, "marker"); ok {
		for i, groupType := range types {
			if groupType.ID == marker {
				types = types[i+1:]
				break
			}
		}
	}
	types = types[min(offset, len(types)):]
	types = types[:min(limit, len(types))]
	return groupTypeListPage{types: types, limited: limit <= len(types)}, nil
}

func publicFilter(params []queryParam) (*bool, *messageFault) {
	public := true
	value, ok := messageQueryParam(params, "is_public")
	if !ok {
		return &public, nil
	}
	if strings.EqualFold(value, "none") {
		return nil, nil
	}
	public, ok = parseBoolString(strings.ToLower(value))
	if !ok {
		return nil, badMessageQuery("Invalid is_public filter [" + value + "]")
	}
	return &public, nil
}

func sortGroupTypes(types []domain.GroupType, keys, directions []string) {
	if len(keys) == 0 {
		return
	}
	for _, key := range []string{"created_at", "id"} {
		if !slices.Contains(keys, key) {
			keys, directions = append(keys, key), append(directions, directions[0])
		}
	}
	slices.SortStableFunc(types, func(a, b domain.GroupType) int {
		for i, key := range keys {
			var order int
			switch key {
			case "name":
				order = strings.Compare(a.Name, b.Name)
			case "id":
				order = strings.Compare(a.ID, b.ID)
			case "description":
				order = strings.Compare(a.Description.Value, b.Description.Value)
			case "created_at":
				order = a.CreatedAt.Compare(b.CreatedAt)
			case "is_public":
				order = strings.Compare(strconv.FormatBool(a.Public), strconv.FormatBool(b.Public))
			}
			if directions[i] == "desc" {
				order = -order
			}
			if order != 0 {
				return order
			}
		}
		return 0
	})
}

func (h handler) showGroupType(w http.ResponseWriter, r *http.Request, _ string) {
	id := pathParam(r, "groupTypeID")
	if id == "default" {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Default group type can not be found.")
		return
	}
	groupType, err := h.service.GetGroupType(h.isAdmin(r), id)
	if err != nil {
		writeGroupTypeError(w, err)
		return
	}
	h.writeGroupType(w, r, http.StatusOK, groupType)
}

func (h handler) writeGroupType(w http.ResponseWriter, r *http.Request, status int, groupType domain.GroupType) {
	writeJSON(w, status, map[string]groupTypeBody{"group_type": h.describeGroupType(r, groupType)})
}

func (h handler) describeGroupType(r *http.Request, groupType domain.GroupType) groupTypeBody {
	body := groupTypeBody{
		ID:          groupType.ID,
		Name:        groupType.Name,
		Description: describeNullableText(groupType.Description),
		IsPublic:    groupType.Public,
	}
	if h.allowed(r, "", "group:access_group_types_specs") {
		specs := describeSpecs(groupType.Specs)
		body.Specs = &specs
	}
	return body
}
