package volume

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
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
	router.Get(groupsPath, h.withProject(fromVersion(3, 13, h.listGroups)))
	router.Get(groupsPath+"/detail", h.withProject(fromVersion(3, 13, h.listGroups)))
	router.Post(groupsPath, h.withProject(h.createGroup))
	router.Post(groupsPath+"/action", h.withProject(h.groupCollectionAction))
	router.Get(groupPath, h.withProject(fromVersion(3, 13, h.findGroup)))
	router.Put(groupPath, h.withProject(h.updateGroup))
	router.Post(groupPath+"/action", h.withProject(h.groupMemberAction))
	h.registerGroupSnapshotRoutes(router)
	h.registerConsistencyGroupRoutes(router)
}

func (h handler) listGroups(w http.ResponseWriter, r *http.Request, projectID string) {
	spec := groupList
	spec.knownMarker = func(marker string) bool {
		_, ok := h.visibleConsistencyGroup(r, projectID, marker)
		return ok
	}
	if fault := checkGroupListQuery(orderedQuery(r.URL.RawQuery), volumeVersion(r), spec); fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	if !h.authorize(w, r, projectID, groupGetAllPolicy) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]struct{}{"groups": {}})
}

func (h handler) findGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	h.refuseReservedGroup(w, r, projectID, pathParam(r, "groupID"))
}

// refuseReservedGroup answers a generic group request for one group: the only
// groups that exist are consistency groups, which these routes do not operate.
func (h handler) refuseReservedGroup(w http.ResponseWriter, r *http.Request, projectID, id string) {
	if _, ok := h.consistencyGroup(w, r, projectID, id); ok {
		writeReservedGroupType(w, h.service.DefaultCGSnapshotGroupTypeID())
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
	group := body.fields["group"]
	volumeTypes := make([]string, len(group.fields["volume_types"].items))
	for i, item := range group.fields["volume_types"].items {
		volumeTypes[i] = item.text
	}
	err := h.service.ValidateGroupCreate(group.fields["group_type"].text, volumeTypes)
	var missingGroupType app.GroupTypeNotFoundError
	var missingVolumeType app.VolumeTypeNotFoundError
	var reserved app.ReservedGroupTypeError
	switch {
	case err == nil && !h.authorize(w, r, projectID, groupCreatePolicy):
	case errors.As(err, &reserved):
		writeFault(w, http.StatusBadRequest, "badRequest", "Group_type "+reserved.ID+
			" is reserved for migrating CGs to groups. Migrated group can only be operated by CG APIs.")
	case errors.As(err, &missingGroupType) && missingGroupType.ByName:
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Group type with name "+missingGroupType.Selector+" could not be found.")
	case errors.As(err, &missingGroupType):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Group type "+missingGroupType.Selector+" could not be found.")
	case errors.As(err, &missingVolumeType) && missingVolumeType.ByName:
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Volume type with name "+missingVolumeType.Selector+" could not be found.")
	case errors.As(err, &missingVolumeType):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume type "+missingVolumeType.Selector+" could not be found.")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the group.")
	}
}

func (h handler) updateGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	if _, ok := checkGroupBody(w, r, 3, 13, groupUpdateSchema); ok {
		h.refuseReservedGroup(w, r, projectID, pathParam(r, "groupID"))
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
		if _, ok := h.consistencyGroup(w, r, projectID, id); ok {
			writeFault(w, http.StatusBadRequest, "badRequest",
				"Invalid group type: Group "+id+" is not a replication group type.")
		}
		return
	}
	h.refuseReservedGroup(w, r, projectID, id)
}

func (h handler) resetGroupStatus(w http.ResponseWriter, r *http.Request, projectID, id, status string) {
	group, ok := h.consistencyGroup(w, r, projectID, id)
	if !ok || !h.authorize(w, r, group.ProjectID, groupResetStatusPolicy) {
		return
	}
	if err := h.service.ResetConsistencyGroup(id, domain.State(strings.ToLower(status))); err != nil {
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
	if snapshotID, present := source.fields["group_snapshot_id"]; present && snapshotID.text != "" {
		writeGroupSnapshotNotFound(w, snapshotID.text)
		return
	}
	h.refuseReservedGroup(w, r, projectID, source.fields["source_group_id"].text)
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
	params.name = strings.TrimSpace(params.name)
	params.description = strings.TrimSpace(params.description)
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
