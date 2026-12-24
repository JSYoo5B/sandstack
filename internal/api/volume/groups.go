package volume

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	groupsPath = projectPath + "/groups"
	groupPath  = groupsPath + "/{groupID}"
)

var groupAttributes = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "user_id", "project_id", "cluster_name", "host",
	"availability_zone", "name", "description", "status", "group_type_id", "group_snapshot_id",
	"source_group_id", "replication_status",
}

var groupActions = []groupAction{
	{name: "delete", major: 3, minor: 13, schema: groupDeleteSchema},
	{name: "create-from-src", major: 3, minor: 14, schema: groupCreateFromSourceSchema, collection: true},
	{name: "reset_status", major: 3, minor: 20, schema: groupResetStatusSchema},
	{name: "enable_replication", major: 3, minor: 38, schema: actionSchema("enable_replication", actionObjectSchema)},
	{name: "disable_replication", major: 3, minor: 38, schema: actionSchema("disable_replication", actionObjectSchema)},
	{name: "failover_replication", major: 3, minor: 38, schema: groupFailoverSchema},
	{
		name: "list_replication_targets", major: 3, minor: 38,
		schema: actionSchema("list_replication_targets", actionObjectSchema),
	},
}

var groupList = groupListSpec{
	resource:     "group",
	attributes:   groupAttributes,
	dropped:      []string{"list_volume"},
	extraFilters: []string{"backend_match_level"},
	missingMarker: func(marker string) string {
		return "Group " + marker + " could not be found."
	},
}

func (h handler) registerGroupRoutes(router chi.Router) {
	h.registerGroupTypeRoutes(router)
	router.Get(groupsPath, h.withProject(fromVersion(3, 13, h.listGroups(false))))
	router.Get(groupsPath+"/detail", h.withProject(fromVersion(3, 13, h.listGroups(true))))
	router.Post(groupsPath, h.withOwningProject(h.createGroup))
	router.Post(groupsPath+"/action", h.withOwningProject(h.groupCollectionAction))
	router.Get(groupPath, h.withProject(fromVersion(3, 13, h.findGroup)))
	router.Put(groupPath, h.withProject(h.updateGroup))
	router.Delete(groupPath, h.withProject(h.deleteGroupByMethod))
	router.Post(groupPath+"/action", h.withProject(h.groupMemberAction))
	h.registerGroupSnapshotRoutes(router)
	h.registerConsistencyGroupRoutes(router)
}

type groupSummary struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type groupSourceFields struct {
	GroupSnapshotID *string `json:"group_snapshot_id"`
	SourceGroupID   *string `json:"source_group_id"`
}

type groupDetail struct {
	ID               string   `json:"id"`
	Status           string   `json:"status"`
	AvailabilityZone string   `json:"availability_zone"`
	CreatedAt        string   `json:"created_at"`
	Name             *string  `json:"name"`
	Description      *string  `json:"description"`
	GroupType        string   `json:"group_type"`
	VolumeTypes      []string `json:"volume_types"`
	*groupSourceFields
	Volumes           *[]string `json:"volumes,omitempty"`
	ReplicationStatus string    `json:"replication_status,omitempty"`
	ProjectID         string    `json:"project_id,omitempty"`
}

type groupsResponse struct {
	Groups any          `json:"groups"`
	Links  []volumeLink `json:"group_links,omitempty"`
}

const replicationDisabled = "disabled"

func (h handler) listGroups(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		spec := groupList
		spec.knownMarker = func(marker string) bool {
			_, ok := h.visibleGroup(r, projectID, marker)
			return ok
		}
		params := orderedQuery(r.URL.RawQuery)
		if fault := checkGroupListQuery(params, volumeVersion(r), spec); fault != nil {
			writeFault(w, fault.status, fault.kind, fault.message)
			return
		}
		if !h.authorize(w, r, projectID, groupGetAllPolicy) {
			return
		}
		filters := generalFilters(params)
		for _, key := range spec.dropped {
			filters = withoutFirstParam(filters, key)
		}
		_, allProjects := messageQueryParam(params, "all_tenants")
		allProjects = allProjects && h.isAdmin(r)
		if allProjects {
			filters = withoutFirstParam(filters, "all_tenants")
		}
		var groups []domain.Group
		if groupFiltersMatch(filters, spec) {
			groups = h.service.Groups(projectID, allProjects)
		}
		page, _ := groupPage(params, filters, groups)
		reserved := h.service.DefaultCGSnapshotGroupTypeID()
		page = slices.DeleteFunc(page, func(group domain.Group) bool { return group.GroupTypeID == reserved })
		response := groupsResponse{}
		if detail {
			details := make([]groupDetail, len(page))
			for i, group := range page {
				details[i] = h.describeGroup(r, group)
			}
			response.Groups = details
		} else {
			summaries := make([]groupSummary, len(page))
			for i, group := range page {
				summaries[i] = groupSummary{ID: group.ID, Name: nullableString(group.Name)}
			}
			response.Groups = summaries
		}
		if pageReachesLimit(params, len(page)) {
			if query, err := url.ParseQuery(r.URL.RawQuery); err == nil {
				response.Links = h.detailListLinks(r, query, Path+projectLinkPath(r)+"/groups", page[len(page)-1].ID)
			}
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func pageReachesLimit(params []queryParam, length int) bool {
	limit := maxDetailPageLimit
	if value, ok := messageQueryParam(params, "limit"); ok {
		parsed, _ := parseLimitParam(value)
		limit = min(parsed, limit)
	}
	return length > 0 && length >= limit
}

func (h handler) describeGroup(r *http.Request, group domain.Group) groupDetail {
	version := volumeVersion(r)
	types := group.VolumeTypeIDs
	if types == nil {
		types = []string{}
	}
	detail := groupDetail{
		ID: group.ID, Status: string(group.State), AvailabilityZone: group.AvailabilityZone,
		CreatedAt: group.CreatedAt.UTC().Format(timestampLayout), Name: nullableString(group.Name),
		Description: nullableString(group.Description), GroupType: group.GroupTypeID, VolumeTypes: types,
	}
	if version.AtLeast(3, 14) {
		detail.groupSourceFields = &groupSourceFields{
			GroupSnapshotID: describeNullableText(domain.NullableText{
				Value: group.GroupSnapshotID, Valid: group.GroupSnapshotID != ""}),
			SourceGroupID: describeNullableText(domain.NullableText{
				Value: group.SourceGroupID, Valid: group.SourceGroupID != ""}),
		}
	}
	if list, ok := messageQueryParam(orderedQuery(r.URL.RawQuery), "list_volume"); ok && version.AtLeast(3, 25) {
		if wanted, _ := parseBoolString(strings.ToLower(list)); wanted {
			volumes := h.service.GroupVolumeIDs(group.ID)
			detail.Volumes = &volumes
		}
	}
	if version.AtLeast(3, 38) {
		detail.ReplicationStatus = replicationDisabled
	}
	if version.AtLeast(3, 58) && h.allowed(r, group.ProjectID, "group:group_project_attribute") {
		detail.ProjectID = group.ProjectID
	}
	return detail
}

// genericGroup looks up a group that the generic routes may operate on.
func (h handler) genericGroup(w http.ResponseWriter, r *http.Request, projectID, id string) (domain.Group, bool) {
	group, ok := h.lookupGroup(w, r, projectID, id)
	if !ok {
		return group, false
	}
	if reserved := h.service.DefaultCGSnapshotGroupTypeID(); group.GroupTypeID == reserved {
		writeReservedGroupType(w, reserved)
		return group, false
	}
	return group, true
}

func (h handler) findGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	if group, ok := h.genericGroup(w, r, projectID, pathParam(r, "groupID")); ok {
		writeJSON(w, http.StatusOK, map[string]groupDetail{"group": h.describeGroup(r, group)})
	}
}

func writeReservedGroupType(w http.ResponseWriter, typeID string) {
	writeFault(w, http.StatusBadRequest, "badRequest", "Group_type "+typeID+
		" is reserved for migrating CGs to groups. Migrated group can only be operated by CG APIs.")
}

func (h handler) createGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkGroupBody(w, r, 3, 13, groupCreateSchema)
	if !ok {
		return
	}
	fields := body.fields["group"].fields
	typeID := fields["group_type"].text
	admin := h.isAdmin(r)
	if !uuids.IsLike(typeID) {
		groupType, err := h.service.GroupTypeByName(admin, typeID)
		if err != nil {
			writeFault(w, http.StatusNotFound, "itemNotFound", "Group type with name "+typeID+" could not be found.")
			return
		}
		typeID = groupType.ID
	}
	if reserved := h.service.DefaultCGSnapshotGroupTypeID(); typeID == reserved {
		writeReservedGroupType(w, reserved)
		return
	}
	if !h.authorize(w, r, projectID, groupCreatePolicy) {
		return
	}
	userID, ok := h.requestUser(w, r)
	if !ok {
		return
	}
	request := app.NewGroup{
		ProjectID: projectID, UserID: userID, Name: strippedText(fields["name"]),
		Description: strippedText(fields["description"]), GroupTypeID: typeID, Admin: admin,
	}
	for _, item := range fields["volume_types"].items {
		request.VolumeTypes = append(request.VolumeTypes, item.text)
	}
	if zone, present := fields["availability_zone"]; present && zone.kind == kindString {
		request.AvailabilityZone = &zone.text
	}
	group, err := h.service.CreateGroup(request)
	if err != nil {
		writeGroupError(w, err, "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]groupSummary{
		"group": {ID: group.ID, Name: nullableString(group.Name)},
	})
}

func writeGroupError(w http.ResponseWriter, err error, groupID string) {
	var missing app.GroupTypeNotFoundError
	if errors.As(err, &missing) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Group type "+missing.Selector+" could not be found.")
		return
	}
	writeConsistencyGroupError(w, err, groupID)
}

func (h handler) updateGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkGroupBody(w, r, 3, 13, groupUpdateSchema)
	if !ok {
		return
	}
	id := pathParam(r, "groupID")
	group, ok := h.genericGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupUpdatePolicy) {
		return
	}
	fields := body.fields["group"].fields
	update := app.GroupUpdate{
		AddVolumes: textOf(fields["add_volumes"]), RemoveVolumes: textOf(fields["remove_volumes"]),
		Admin: h.isAdmin(r),
	}
	if name := strippedText(fields["name"]); name.Valid {
		update.Name = &name.Value
	}
	if description := strippedText(fields["description"]); description.Valid {
		update.Description = &description.Value
	}
	if err := h.service.UpdateGroup(id, update); err != nil {
		writeGroupError(w, err, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func (h handler) deleteGroup(w http.ResponseWriter, r *http.Request, projectID, id string, fields *jsonValue) {
	group, ok := h.genericGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupDeletePolicy) {
		return
	}
	deleteVolumes := false
	if value, present := fields.fields["delete-volumes"]; present {
		deleteVolumes, _ = parseCinderBoolean(value.raw)
	}
	if err := h.service.DeleteGroup(id, deleteVolumes); err != nil {
		writeGroupError(w, err, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

// Cinder finds no delete method on its groups controller and dispatches the
// route to the delete action instead.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L977-L1009
func (h handler) deleteGroupByMethod(w http.ResponseWriter, r *http.Request, projectID string) {
	if body, ok := checkGroupBody(w, r, 3, 13, groupDeleteSchema); ok {
		h.deleteGroup(w, r, projectID, pathParam(r, "groupID"), body.fields["delete"])
	}
}

func (h handler) groupMemberAction(w http.ResponseWriter, r *http.Request, projectID string) {
	name, body, ok := checkGroupAction(w, r, groupActions, false)
	if !ok {
		return
	}
	id := pathParam(r, "groupID")
	if status, present := body.fields["status"]; present {
		h.resetGroupStatus(w, r, projectID, id, status.text)
		return
	}
	if strings.Contains(name, "replication") {
		group, ok := h.lookupGroup(w, r, projectID, id)
		if ok && h.authorize(w, r, group.ProjectID, "group:"+name) {
			writeGroupError(w, h.service.CheckGroupReplication(id, name), id)
		}
		return
	}
	h.deleteGroup(w, r, projectID, id, body)
}

func (h handler) resetGroupStatus(w http.ResponseWriter, r *http.Request, projectID, id, status string) {
	group, ok := h.lookupGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupResetStatusPolicy) {
		return
	}
	if err := h.service.ResetGroup(id, domain.State(strings.ToLower(status))); err != nil {
		writeGroupNotFound(w, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func (h handler) groupCollectionAction(w http.ResponseWriter, r *http.Request, projectID string) {
	_, source, ok := checkGroupAction(w, r, groupActions, true)
	if !ok {
		return
	}
	request := app.NewGroupCopy{
		ProjectID: projectID, Name: strippedText(source.fields["name"]),
		Description: strippedText(source.fields["description"]),
	}
	var sourceTypeID string
	if request.GroupSnapshotID = textOf(source.fields["group_snapshot_id"]); request.GroupSnapshotID != "" {
		snapshot, found := h.lookupGroupSnapshot(w, r, projectID, request.GroupSnapshotID)
		if !found {
			return
		}
		sourceTypeID = snapshot.GroupTypeID
	} else {
		request.SourceGroupID = textOf(source.fields["source_group_id"])
		group, found := h.lookupGroup(w, r, projectID, request.SourceGroupID)
		if !found {
			return
		}
		sourceTypeID = group.GroupTypeID
	}
	if reserved := h.service.DefaultCGSnapshotGroupTypeID(); sourceTypeID == reserved {
		writeReservedGroupType(w, reserved)
		return
	}
	if !h.authorize(w, r, projectID, groupCreatePolicy) {
		return
	}
	if group, ok := h.copyGroup(w, r, request); ok {
		writeJSON(w, http.StatusAccepted, map[string]groupSummary{
			"group": {ID: group.ID, Name: nullableString(group.Name)},
		})
	}
}

func (h handler) copyGroup(w http.ResponseWriter, r *http.Request, request app.NewGroupCopy) (domain.Group, bool) {
	userID, ok := h.requestUser(w, r)
	if !ok {
		return domain.Group{}, false
	}
	request.UserID = userID
	group, err := h.service.CopyGroup(request)
	switch {
	case errors.Is(err, app.ErrGroupSnapshotNotFound):
		writeGroupSnapshotNotFound(w, request.GroupSnapshotID)
	case err != nil:
		writeGroupError(w, err, request.SourceGroupID)
	default:
		return group, true
	}
	return group, false
}

func writeGroupNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Group "+id+" could not be found.")
}

func groupedVolumeParams(
	params createVolumeParams, sourceVolumeID, consistencyGroupID, groupID *string,
) (createVolumeParams, error) {
	if sourceVolumeID != nil {
		if !resourceUUID.MatchString(*sourceVolumeID) {
			return createVolumeParams{}, errors.New("volume source_volid must be a UUID")
		}
		params.sourceVolumeID = *sourceVolumeID
	}
	if consistencyGroupID != nil && !resourceUUID.MatchString(*consistencyGroupID) {
		return createVolumeParams{}, errors.New("volume consistencygroup_id must be a UUID")
	}
	if utf8.RuneCountInString(params.volumeType) > maxVolumeTextLength {
		return createVolumeParams{}, errors.New("volume type may contain up to 255 characters")
	}
	params.name = pythontext.TrimSpace(params.name)
	params.description = pythontext.TrimSpace(params.description)
	if utf8.RuneCountInString(params.name) > maxVolumeTextLength ||
		utf8.RuneCountInString(params.description) > maxVolumeTextLength {
		return createVolumeParams{}, errors.New("volume name and description may contain up to 255 characters")
	}
	params.groupID = consistencyGroupID
	if params.groupID == nil {
		params.groupID = groupID
	}
	return params, nil
}
