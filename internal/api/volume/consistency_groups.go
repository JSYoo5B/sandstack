package volume

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	consistencyGroupsPath = projectPath + "/consistencygroups"
	consistencyGroupPath  = consistencyGroupsPath + "/{groupID}"
	cgsnapshotsPath       = projectPath + "/cgsnapshots"
	cgsnapshotPath        = cgsnapshotsPath + "/{cgsnapshotID}"
)

type consistencyGroupSummary struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type consistencyGroupDetail struct {
	ID               string   `json:"id"`
	Status           string   `json:"status"`
	AvailabilityZone string   `json:"availability_zone"`
	CreatedAt        string   `json:"created_at"`
	Name             *string  `json:"name"`
	Description      *string  `json:"description"`
	VolumeTypes      []string `json:"volume_types"`
}

type consistencyGroupList struct {
	Groups any          `json:"consistencygroups"`
	Links  []volumeLink `json:"consistencygroup_links,omitempty"`
}

func (h handler) registerConsistencyGroupRoutes(router chi.Router) {
	router.Get(consistencyGroupsPath, h.withProject(h.listConsistencyGroups(false)))
	router.Get(consistencyGroupsPath+"/detail", h.withProject(h.listConsistencyGroups(true)))
	router.Post(consistencyGroupsPath, h.withProject(h.createConsistencyGroup))
	router.Post(consistencyGroupsPath+"/create_from_src", h.withProject(h.createConsistencyGroupFromSource))
	router.Get(consistencyGroupPath, h.withProject(h.showConsistencyGroup))
	router.Put(consistencyGroupPath, h.withProject(h.updateConsistencyGroup(false)))
	router.Put(consistencyGroupPath+"/update", h.withProject(h.updateConsistencyGroup(true)))
	router.Post(consistencyGroupPath+"/delete", h.withProject(h.deleteConsistencyGroup))
	router.Get(cgsnapshotsPath, h.withProject(h.listCgsnapshots))
	router.Get(cgsnapshotsPath+"/detail", h.withProject(h.listCgsnapshots))
	router.Post(cgsnapshotsPath, h.withProject(h.createCgsnapshot))
	router.Get(cgsnapshotPath, h.withProject(findCgsnapshot))
	router.Delete(cgsnapshotPath, h.withProject(findCgsnapshot))
}

func (h handler) visibleGroup(
	r *http.Request, projectID, id string,
) (domain.Group, bool) {
	group, ok := h.service.Group(id)
	return group, ok && (group.ProjectID == projectID || h.isAdmin(r))
}

// consistencyGroup looks a group up and applies group:get, as every Cinder
// route that names a group does.
func (h handler) lookupGroup(
	w http.ResponseWriter, r *http.Request, projectID, id string,
) (domain.Group, bool) {
	group, ok := h.visibleGroup(r, projectID, id)
	if !ok {
		writeGroupNotFound(w, id)
		return group, false
	}
	return group, h.authorize(w, r, group.ProjectID, groupGetPolicy)
}

func (h handler) showConsistencyGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	if group, ok := h.lookupGroup(w, r, projectID, pathParam(r, "groupID")); ok {
		writeJSON(w, http.StatusOK,
			map[string]consistencyGroupDetail{"consistencygroup": describeConsistencyGroup(group)})
	}
}

func (h handler) createConsistencyGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkConsistencyGroupBody(w, r, consistencyGroupCreateSchema)
	if !ok || !h.authorize(w, r, projectID, groupCreatePolicy) {
		return
	}
	fields := body.fields["consistencygroup"].fields
	name := strippedText(fields["name"])
	types := fields["volume_types"]
	if isFalsy(types) {
		writeFault(w, http.StatusBadRequest, "badRequest", "volume_types must be provided to create "+
			"consistency group "+cmp.Or(name.Value, pythonNone(name.Valid))+".")
		return
	}
	if types.kind != kindString {
		writeConsistencyGroupServerError(w)
		return
	}
	request := app.NewConsistencyGroup{
		ProjectID: projectID, Name: name, Description: strippedText(fields["description"]),
		VolumeTypes: strings.Split(strings.TrimRight(types.text, ","), ","),
	}
	if zone, present := fields["availability_zone"]; present && zone.kind != kindNull {
		text := pythonText(zone.raw)
		request.AvailabilityZone = &text
	}
	group, err := h.service.CreateConsistencyGroup(request)
	if err != nil {
		writeConsistencyGroupError(w, err, "")
		return
	}
	writeConsistencyGroupSummary(w, group.ID, group.Name)
}

func (h handler) createConsistencyGroupFromSource(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkConsistencyGroupBody(w, r, consistencyGroupFromSourceSchema)
	if !ok || !h.authorize(w, r, projectID, groupCreatePolicy) {
		return
	}
	fields := body.fields["consistencygroup-from-src"].fields
	name := strippedText(fields["name"])
	cgsnapshotID, sourceID := textOf(fields["cgsnapshot_id"]), textOf(fields["source_cgid"])
	label := cmp.Or(name.Value, pythonNone(name.Valid))
	switch {
	case cgsnapshotID == "" && sourceID == "":
		writeFault(w, http.StatusBadRequest, "badRequest", "Either 'cgsnapshot_id' or 'source_cgid' must be "+
			"provided to create consistency group "+label+" from source.")
	case cgsnapshotID != "" && sourceID != "":
		writeFault(w, http.StatusBadRequest, "badRequest", "Cannot provide both 'cgsnapshot_id' and "+
			"'source_cgid' to create consistency group "+label+" from source.")
	case cgsnapshotID != "":
		writeGroupSnapshotNotFound(w, cgsnapshotID)
	default:
		if _, ok := h.lookupGroup(w, r, projectID, sourceID); !ok {
			return
		}
		err := h.service.CreateConsistencyGroupFromSource(
			projectID, sourceID, name, strippedText(fields["description"]))
		writeConsistencyGroupError(w, err, sourceID)
	}
}

func (h handler) updateConsistencyGroup(extensionRoute bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		body, ok := checkConsistencyGroupBody(w, r, consistencyGroupUpdateSchema)
		if !ok {
			return
		}
		id := pathParam(r, "groupID")
		group, ok := h.lookupGroup(w, r, projectID, id)
		if !ok || !h.authorize(w, r, group.ProjectID, groupUpdatePolicy) {
			return
		}
		fields := body.fields["consistencygroup"].fields
		name, description := strippedText(fields["name"]), strippedText(fields["description"])
		update := app.GroupUpdate{
			AddVolumes: textOf(fields["add_volumes"]), RemoveVolumes: textOf(fields["remove_volumes"]),
		}
		if name.Valid {
			update.Name = &name.Value
		}
		if description.Valid {
			update.Description = &description.Value
		}
		noVolumes := update.AddVolumes == "" && update.RemoveVolumes == ""
		switch {
		case !extensionRoute && volumeVersion(r).AtLeast(3, 6):
			if noVolumes && !name.Valid && !description.Valid {
				writeFault(w, http.StatusBadRequest, "badRequest", "Must specify one or more of the following keys "+
					"to update: name, description, add_volumes, remove_volumes.")
				return
			}
		case noVolumes && name.Value == "" && description.Value == "":
			writeFault(w, http.StatusBadRequest, "badRequest", "Name, description, add_volumes, and remove_volumes "+
				"can not be all empty in the request body.")
			return
		}
		if err := h.service.UpdateGroup(id, update); err != nil {
			writeConsistencyGroupError(w, err, id)
			return
		}
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) deleteConsistencyGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedBodyMessage)
		return
	}
	force := false
	if len(data) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(data))
		body, ok := checkConsistencyGroupBody(w, r, consistencyGroupDeleteSchema)
		if !ok {
			return
		}
		if group, present := body.fields["consistencygroup"]; present {
			if value, set := group.fields["force"]; set {
				force, _ = parseCinderBoolean(value.raw)
			}
		}
	}
	id := pathParam(r, "groupID")
	group, ok := h.lookupGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupDeletePolicy) {
		return
	}
	if err := h.service.DeleteGroup(id, force); err != nil {
		writeConsistencyGroupError(w, err, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func (h handler) listConsistencyGroups(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !h.authorize(w, r, projectID, groupGetAllPolicy) {
			return
		}
		params := orderedQuery(r.URL.RawQuery)
		spec := groupList
		spec.dropped = nil
		allProjects := false
		if h.isAdmin(r) {
			_, allProjects = messageQueryParam(params, "all_tenants")
			spec.dropped = []string{"all_tenants"}
		}
		spec.knownMarker = func(marker string) bool {
			_, ok := h.visibleGroup(r, projectID, marker)
			return ok
		}
		if fault := checkGroupListQuery(params, Version{Major: 3}, spec); fault != nil {
			writeFault(w, fault.status, fault.kind, fault.message)
			return
		}
		filters := generalFilters(params)
		for _, key := range spec.dropped {
			filters = withoutFirstParam(filters, key)
		}
		if allProjects {
			projectID = ""
		}
		var groups []domain.Group
		if groupFiltersMatch(filters, spec) {
			groups = h.service.Groups(projectID)
		}
		page, limited := groupPage(params, filters, groups)
		response := consistencyGroupList{}
		if detail {
			details := make([]consistencyGroupDetail, len(page))
			for i, group := range page {
				details[i] = describeConsistencyGroup(group)
			}
			response.Groups = details
		} else {
			summaries := make([]consistencyGroupSummary, len(page))
			for i, group := range page {
				summaries[i] = consistencyGroupSummary{ID: group.ID, Name: nullableString(group.Name)}
			}
			response.Groups = summaries
		}
		if query, err := url.ParseQuery(r.URL.RawQuery); err == nil && limited {
			response.Links = h.detailListLinks(r, query, Path+projectLinkPath(r)+"/consistencygroups",
				page[len(page)-1].ID)
		}
		writeJSON(w, http.StatusOK, response)
	}
}

// groupPage filters, sorts, and pages groups. It reports whether
// the page is as long as the limit, which Cinder answers with a next link.
func groupPage(
	params, filters []queryParam, groups []domain.Group,
) ([]domain.Group, bool) {
	groups = slices.DeleteFunc(groups, func(group domain.Group) bool {
		return slices.ContainsFunc(filters, func(filter queryParam) bool {
			if filter.key == "backend_match_level" {
				return false
			}
			value, ok := groupColumn(group, filter.key)
			return !ok || value != filter.value
		})
	})
	keys, directions, _ := messageSortParams(params)
	first := "desc"
	if len(directions) > 0 {
		first = directions[0]
	}
	for _, key := range []string{"created_at", "id"} {
		if !slices.Contains(keys, key) {
			keys, directions = append(keys, key), append(directions, first)
		}
	}
	slices.SortStableFunc(groups, func(a, b domain.Group) int {
		for i, key := range keys {
			left, _ := groupColumn(a, key)
			right, _ := groupColumn(b, key)
			order := strings.Compare(left, right)
			if key == "created_at" {
				order = a.CreatedAt.Compare(b.CreatedAt)
			}
			if i < len(directions) && directions[i] == "desc" {
				order = -order
			}
			if order != 0 {
				return order
			}
		}
		return 0
	})
	if marker, ok := messageQueryParam(params, "marker"); ok {
		index := slices.IndexFunc(groups, func(group domain.Group) bool { return group.ID == marker })
		groups = groups[index+1:]
	}
	if value, ok := messageQueryParam(params, "offset"); ok {
		offset, _ := parseVolumeListOffset(value)
		groups = groups[min(offset, len(groups)):]
	}
	limit := maxDetailPageLimit
	if value, ok := messageQueryParam(params, "limit"); ok {
		parsed, _ := parseLimitParam(value)
		limit = min(parsed, limit)
	}
	groups = groups[:min(limit, len(groups))]
	return groups, len(groups) > 0 && limit <= len(groups)
}

func groupColumn(group domain.Group, column string) (string, bool) {
	switch column {
	case "id":
		return group.ID, true
	case "name":
		return group.Name.Value, group.Name.Valid
	case "description":
		return group.Description.Value, group.Description.Valid
	case "status":
		return string(group.State), true
	case "availability_zone":
		return group.AvailabilityZone, true
	case "project_id":
		return group.ProjectID, true
	case "user_id":
		return group.UserID, group.UserID != ""
	case "group_type_id":
		return group.GroupTypeID, true
	case "group_snapshot_id":
		return group.GroupSnapshotID, group.GroupSnapshotID != ""
	case "source_group_id":
		return group.SourceGroupID, group.SourceGroupID != ""
	case "replication_status":
		return replicationDisabled, true
	}
	return "", false
}

func (h handler) listCgsnapshots(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, groupSnapshotGetAllPolicy) {
		return
	}
	params := orderedQuery(r.URL.RawQuery)
	if value, ok := messageQueryParam(params, "limit"); ok {
		if _, err := parseLimitParam(value); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
	}
	if value, ok := messageQueryParam(params, "offset"); ok {
		if _, err := parseVolumeListOffset(value); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string][]struct{}{"cgsnapshots": {}})
}

func (h handler) createCgsnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkConsistencyGroupBody(w, r, cgsnapshotCreateSchema)
	if !ok {
		return
	}
	id := body.fields["cgsnapshot"].fields["consistencygroup_id"].text
	group, ok := h.lookupGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupSnapshotCreatePolicy) {
		return
	}
	writeConsistencyGroupError(w, h.service.CheckCgsnapshotCreate(id), id)
}

func findCgsnapshot(w http.ResponseWriter, r *http.Request, _ string) {
	writeGroupSnapshotNotFound(w, pathParam(r, "cgsnapshotID"))
}

func checkConsistencyGroupBody(w http.ResponseWriter, r *http.Request, schema jsonSchema) (*jsonValue, bool) {
	body, ok := readGroupBody(w, r)
	if !ok {
		return nil, false
	}
	if fault := schema.validate(body); fault != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fault.String())
		return nil, false
	}
	return body, true
}

func writeConsistencyGroupError(w http.ResponseWriter, err error, groupID string) {
	var refusal app.GroupRefusalError
	var missingType app.VolumeTypeNotFoundError
	switch {
	case writeQuotaFault(w, err, app.GroupLimitQuotaKind):
	case errors.As(err, &refusal):
		writeFault(w, http.StatusBadRequest, "badRequest", refusal.Message)
	case errors.As(err, &missingType) && missingType.ByName:
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Volume type with name "+missingType.Selector+" could not be found.")
	case errors.As(err, &missingType):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+missingType.Selector+" could not be found.")
	case errors.Is(err, app.ErrGroupNotFound):
		writeGroupNotFound(w, groupID)
	default:
		writeConsistencyGroupServerError(w)
	}
}

func writeConsistencyGroupServerError(w http.ResponseWriter) {
	writeFault(w, http.StatusInternalServerError, "computeFault",
		"The server has either erred or is incapable of performing the requested operation.")
}

func writeConsistencyGroupSummary(w http.ResponseWriter, id string, name domain.NullableText) {
	writeJSON(w, http.StatusAccepted, map[string]consistencyGroupSummary{
		"consistencygroup": {ID: id, Name: nullableString(name)},
	})
}

func describeConsistencyGroup(group domain.Group) consistencyGroupDetail {
	types := group.VolumeTypeIDs
	if types == nil {
		types = []string{}
	}
	return consistencyGroupDetail{
		ID: group.ID, Status: string(group.State), AvailabilityZone: group.AvailabilityZone,
		CreatedAt: group.CreatedAt.UTC().Format(timestampLayout), Name: nullableString(group.Name),
		Description: nullableString(group.Description), VolumeTypes: types,
	}
}

func strippedText(value *jsonValue) domain.NullableText {
	if value == nil || value.kind != kindString {
		return domain.NullableText{}
	}
	return domain.NullableText{Value: pythontext.TrimSpace(value.text), Valid: true}
}

func textOf(value *jsonValue) string {
	if value == nil {
		return ""
	}
	return value.text
}

func pythonNone(valid bool) string {
	if valid {
		return ""
	}
	return "None"
}

func isFalsy(value *jsonValue) bool {
	switch string(value.raw) {
	case `""`, "null", "false", "[]", "{}", "0":
		return true
	}
	return false
}

func nullableString(text domain.NullableText) *string {
	if !text.Valid {
		return nil
	}
	return &text.Value
}
