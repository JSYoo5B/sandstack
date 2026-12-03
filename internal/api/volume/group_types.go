package volume

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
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
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	IsPublic    bool   `json:"is_public"`
}

type groupTypesResponse struct {
	GroupTypes []groupTypeBody `json:"group_types"`
	Links      []volumeLink    `json:"group_type_links,omitempty"`
}

func (h handler) registerGroupTypeRoutes(router chi.Router) {
	router.Get(groupTypesPath, h.withProject(fromVersion(3, 11, h.listGroupTypes)))
	router.Post(groupTypesPath, h.withProject(withoutQuery(
		refuseGroupChange(groupTypeCreateSchema, "group:group_types:create"))))
	router.Get(groupTypePath, h.withProject(fromVersion(3, 11, withoutQuery(h.showGroupType))))
	router.Put(groupTypePath, h.withProject(withoutQuery(
		refuseGroupChange(groupTypeUpdateSchema, "group:group_types:update"))))
	router.Delete(groupTypePath, h.withProject(fromVersion(3, 11, withoutQuery(
		refuseGroupRequest("group:group_types:delete")))))
	router.Get(groupSpecsPath, h.withProject(fromVersion(3, 11, withoutQuery(
		refuseGroupRequest("group:group_types_specs:get_all")))))
	router.Post(groupSpecsPath, h.withProject(withoutQuery(
		refuseGroupChange(groupSpecsCreateSchema, "group:group_types_specs:create"))))
	router.Get(groupSpecPath, h.withProject(fromVersion(3, 11, withoutQuery(
		refuseGroupRequest("group:group_types_specs:get")))))
	router.Put(groupSpecPath, h.withProject(withoutQuery(
		refuseGroupChange(groupSpecUpdateSchema, "group:group_types_specs:update"))))
	router.Delete(groupSpecPath, h.withProject(fromVersion(3, 11, withoutQuery(
		refuseGroupRequest("group:group_types_specs:delete")))))
}

func refuseGroupRequest(rule string) projectHandler {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		writePolicyRefusal(w, rule)
	}
}

func refuseGroupChange(schema jsonSchema, rule string) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		if _, ok := checkGroupBody(w, r, 3, 11, schema); ok {
			writePolicyRefusal(w, rule)
		}
	}
}

func (h handler) listGroupTypes(w http.ResponseWriter, r *http.Request, projectID string) {
	params := orderedQuery(r.URL.RawQuery)
	page, fault := groupTypePage(params, h.service.ListGroupTypes())
	if fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	response := groupTypesResponse{GroupTypes: make([]groupTypeBody, len(page.types))}
	for i, groupType := range page.types {
		response.GroupTypes[i] = describeGroupType(groupType)
	}
	if len(page.types) > 0 && page.limited {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err == nil {
			response.Links = h.detailListLinks(r, query, Path+"/"+projectID+"/group_types",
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

func (h handler) showGroupType(w http.ResponseWriter, r *http.Request, _ string) {
	id := pathParam(r, "groupTypeID")
	if id == "default" {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Default group type can not be found.")
		return
	}
	groupType, err := h.service.GetGroupType(id)
	switch {
	case errors.Is(err, app.ErrGroupTypeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Group type "+id+" could not be found.")
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the group type.")
	default:
		writeJSON(w, http.StatusOK, map[string]groupTypeBody{"group_type": describeGroupType(groupType)})
	}
}

func describeGroupType(groupType domain.GroupType) groupTypeBody {
	return groupTypeBody{
		ID:          groupType.ID,
		Name:        groupType.Name,
		Description: groupType.Description,
		IsPublic:    groupType.Public,
	}
}
