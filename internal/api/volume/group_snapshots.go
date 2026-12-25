package volume

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	groupSnapshotsPath = projectPath + "/group_snapshots"
	groupSnapshotPath  = groupSnapshotsPath + "/{groupSnapshotID}"
)

var groupSnapshotAttributes = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "group_id", "user_id", "project_id",
	"name", "description", "status", "group_type_id",
}

var groupSnapshotActions = []groupAction{
	{name: "reset_status", major: 3, minor: 19, schema: groupSnapshotResetStatusSchema},
}

var groupSnapshotList = groupListSpec{
	resource:     "group_snapshot",
	attributes:   groupSnapshotAttributes,
	filtersFirst: true,
	missingMarker: func(marker string) string {
		return "GroupSnapshot " + marker + " could not be found."
	},
}

type groupSnapshotSummary struct {
	ID          string  `json:"id"`
	Name        *string `json:"name"`
	GroupTypeID string  `json:"group_type_id,omitempty"`
}

type groupSnapshotDetail struct {
	ID          string  `json:"id"`
	GroupID     string  `json:"group_id"`
	GroupTypeID string  `json:"group_type_id"`
	Status      string  `json:"status"`
	CreatedAt   string  `json:"created_at"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	ProjectID   string  `json:"project_id,omitempty"`
}

type groupSnapshotsResponse struct {
	GroupSnapshots any          `json:"group_snapshots"`
	Links          []volumeLink `json:"group_snapshot_links,omitempty"`
}

func (h handler) registerGroupSnapshotRoutes(router chi.Router) {
	router.Get(groupSnapshotsPath, h.withProject(fromVersion(3, 14, h.listGroupSnapshots(false))))
	router.Get(groupSnapshotsPath+"/detail", h.withProject(fromVersion(3, 14, h.listGroupSnapshots(true))))
	router.Post(groupSnapshotsPath, h.withOwningProject(h.createGroupSnapshot))
	router.Get(groupSnapshotPath, h.withProject(fromVersion(3, 14, h.findGroupSnapshot)))
	router.Put(groupSnapshotPath, h.withMissingMethod(updateGroupSnapshot))
	router.Delete(groupSnapshotPath, h.withProject(fromVersion(3, 14, h.deleteGroupSnapshot)))
	router.Post(groupSnapshotPath+"/action", h.withProject(h.groupSnapshotAction))
}

func updateGroupSnapshot(w http.ResponseWriter, r *http.Request, _ string) {
	if _, ok := readJSONBody(w, r, "group snapshot"); ok {
		writeNoSuchAction(w, "update")
	}
}

func (h handler) listGroupSnapshots(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		version := volumeVersion(r)
		var params, filters []queryParam
		matches, allProjects := true, false
		spec := groupSnapshotList
		// Cinder lists with elevated rights, so the marker may be of any project.
		// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L931-L942
		spec.knownMarker = func(marker string) bool {
			_, ok := h.service.GroupSnapshot(marker)
			return ok
		}
		if version.AtLeast(3, 29) {
			if refuseUndecodableQuery(w, r) {
				return
			}
			params = orderedQuery(r.URL.RawQuery)
			if fault := checkGroupListQuery(params, version, spec); fault != nil {
				writeFault(w, fault.status, fault.kind, fault.message)
				return
			}
			filters = generalFilters(params)
			if _, all := messageQueryParam(params, "all_tenants"); all && h.isAdmin(r) {
				filters, allProjects = withoutFirstParam(filters, "all_tenants"), true
			}
			matches = groupFiltersMatch(filters, spec)
		}
		if !h.authorize(w, r, projectID, groupSnapshotGetAllPolicy) {
			return
		}
		// Below 3.29 the links are the first to read the query.
		if refuseUndecodableQuery(w, r) {
			return
		}
		var snapshots []domain.GroupSnapshot
		if matches {
			snapshots = h.service.GroupSnapshots(projectID, allProjects)
		}
		page, _ := pageByColumns(params, filters, snapshots, h.service.GroupSnapshot, groupSnapshotColumn,
			func(snapshot domain.GroupSnapshot) time.Time { return snapshot.CreatedAt })
		full := pageReachesLimit(params, len(page))
		var last string
		if full {
			last = page[len(page)-1].ID
		}
		reserved := h.service.DefaultCGSnapshotGroupTypeID()
		page = slices.DeleteFunc(page, func(snapshot domain.GroupSnapshot) bool {
			return snapshot.GroupTypeID == reserved
		})
		response := groupSnapshotsResponse{}
		if detail {
			details := make([]groupSnapshotDetail, len(page))
			for i, snapshot := range page {
				details[i] = h.describeGroupSnapshot(r, snapshot)
			}
			response.GroupSnapshots = details
		} else {
			summaries := make([]groupSnapshotSummary, len(page))
			for i, snapshot := range page {
				summaries[i] = groupSnapshotSummary{ID: snapshot.ID, Name: nullableString(snapshot.Name)}
			}
			response.GroupSnapshots = summaries
		}
		if full {
			response.Links = h.detailListLinks(r, webob.Query(r.URL.RawQuery), Path+projectLinkPath(r)+"/group_snapshots", last)
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func groupSnapshotColumn(snapshot domain.GroupSnapshot, column string) (string, bool) {
	switch column {
	case "id":
		return snapshot.ID, true
	case "group_id":
		return snapshot.GroupID, true
	case "user_id":
		return snapshot.UserID, snapshot.UserID != ""
	case "project_id":
		return snapshot.ProjectID, true
	case "name":
		return snapshot.Name.Value, snapshot.Name.Valid
	case "description":
		return snapshot.Description.Value, snapshot.Description.Valid
	case "status":
		return string(snapshot.State), true
	case "group_type_id":
		return snapshot.GroupTypeID, true
	}
	return "", false
}

func (h handler) describeGroupSnapshot(r *http.Request, snapshot domain.GroupSnapshot) groupSnapshotDetail {
	detail := groupSnapshotDetail{
		ID: snapshot.ID, GroupID: snapshot.GroupID, GroupTypeID: snapshot.GroupTypeID,
		Status: string(snapshot.State), CreatedAt: snapshot.CreatedAt.UTC().Format(timestampLayout),
		Name: nullableString(snapshot.Name), Description: nullableString(snapshot.Description),
	}
	if volumeVersion(r).AtLeast(3, 58) && h.allowed(r, snapshot.ProjectID, groupSnapshotProjectPolicy) {
		detail.ProjectID = snapshot.ProjectID
	}
	return detail
}

func (h handler) visibleGroupSnapshot(r *http.Request, projectID, id string) (domain.GroupSnapshot, bool) {
	snapshot, ok := h.service.GroupSnapshot(id)
	return snapshot, ok && (snapshot.ProjectID == projectID || h.isAdmin(r))
}

// lookupGroupSnapshot looks a group snapshot up and applies the get policy, as
// every Cinder route that names one does.
func (h handler) lookupGroupSnapshot(
	w http.ResponseWriter, r *http.Request, projectID, id string,
) (domain.GroupSnapshot, bool) {
	snapshot, ok := h.visibleGroupSnapshot(r, projectID, id)
	if !ok {
		writeGroupSnapshotNotFound(w, id)
		return snapshot, false
	}
	return snapshot, h.authorize(w, r, snapshot.ProjectID, groupSnapshotGetPolicy)
}

func (h handler) genericGroupSnapshot(
	w http.ResponseWriter, r *http.Request, projectID string,
) (domain.GroupSnapshot, bool) {
	snapshot, ok := h.lookupGroupSnapshot(w, r, projectID, pathParam(r, "groupSnapshotID"))
	if ok && snapshot.GroupTypeID == h.service.DefaultCGSnapshotGroupTypeID() {
		writeReservedGroupSnapshotType(w, snapshot.GroupTypeID)
		return snapshot, false
	}
	return snapshot, ok
}

func writeReservedGroupSnapshotType(w http.ResponseWriter, typeID string) {
	writeFault(w, http.StatusBadRequest, "badRequest", "Group_type "+typeID+
		" is reserved for migrating CGs to groups. Migrated group snapshots can only be operated by CG "+
		"snapshot APIs.")
}

func (h handler) findGroupSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	if snapshot, ok := h.genericGroupSnapshot(w, r, projectID); ok {
		writeJSON(w, http.StatusOK,
			map[string]groupSnapshotDetail{"group_snapshot": h.describeGroupSnapshot(r, snapshot)})
	}
}

func (h handler) createGroupSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkGroupBody(w, r, 3, 14, groupSnapshotCreateSchema)
	if !ok {
		return
	}
	fields := body.fields["group_snapshot"].fields
	group, ok := h.lookupGroup(w, r, projectID, fields["group_id"].text)
	if !ok {
		return
	}
	if group.GroupTypeID == h.service.DefaultCGSnapshotGroupTypeID() {
		writeReservedGroupSnapshotType(w, group.GroupTypeID)
		return
	}
	created, ok := h.takeGroupSnapshot(w, r, projectID, group,
		givenText(fields["name"]), givenText(fields["description"]))
	if ok {
		writeJSON(w, http.StatusAccepted, map[string]groupSnapshotSummary{"group_snapshot": {
			ID: created.ID, Name: nullableString(created.Name), GroupTypeID: created.GroupTypeID,
		}})
	}
}

func givenText(value *jsonValue) domain.NullableText {
	if value == nil || value.kind != kindString {
		return domain.NullableText{}
	}
	return domain.NullableText{Value: value.text, Valid: true}
}

func (h handler) takeGroupSnapshot(
	w http.ResponseWriter, r *http.Request, projectID string, group domain.Group,
	name, description domain.NullableText,
) (domain.GroupSnapshot, bool) {
	if !h.authorize(w, r, group.ProjectID, groupSnapshotCreatePolicy) {
		return domain.GroupSnapshot{}, false
	}
	userID, ok := h.requestUser(w, r)
	if !ok {
		return domain.GroupSnapshot{}, false
	}
	created, err := h.service.CreateGroupSnapshot(app.NewGroupSnapshot{
		ProjectID: projectID, UserID: userID, GroupID: group.ID, Name: name, Description: description,
		Admin: h.isAdmin(r),
		Authorize: func(volumeProjectID string) error {
			return h.authorizeAll(r, volumeProjectID, snapshotCreatePolicy)
		},
	})
	var refusal app.PolicyError
	if errors.As(err, &refusal) {
		writePolicyRefusal(w, refusal.Action)
		return created, false
	}
	var hiddenType app.HiddenVolumeTypeError
	if errors.As(err, &hiddenType) {
		writeVolumeTypeIDNotFound(w, hiddenType.ID)
		return created, false
	}
	if err != nil {
		writeGroupError(w, err, group.ID)
		return created, false
	}
	return created, true
}

func (h handler) deleteGroupSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	if snapshot, ok := h.genericGroupSnapshot(w, r, projectID); ok {
		h.removeGroupSnapshot(w, r, snapshot, "Error occurred when deleting group snapshot "+snapshot.ID+".")
	}
}

// removeGroupSnapshot deletes a group snapshot. Cinder's controllers replace a
// frozen backend's refusal with their own message.
func (h handler) removeGroupSnapshot(
	w http.ResponseWriter, r *http.Request, snapshot domain.GroupSnapshot, frozen string,
) {
	if !h.authorize(w, r, snapshot.ProjectID, groupSnapshotDeletePolicy) {
		return
	}
	err := h.service.DeleteGroupSnapshot(snapshot.ID)
	var refusal app.GroupRefusalError
	switch {
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", frozen)
	case errors.As(err, &refusal):
		writeFault(w, http.StatusBadRequest, "badRequest", refusal.Message)
	case errors.Is(err, app.ErrGroupSnapshotNotFound):
		writeGroupSnapshotNotFound(w, snapshot.ID)
	case err != nil:
		writeConsistencyGroupServerError(w)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) groupSnapshotAction(w http.ResponseWriter, r *http.Request, projectID string) {
	_, body, ok := checkGroupAction(w, r, groupSnapshotActions, false)
	if !ok {
		return
	}
	id := pathParam(r, "groupSnapshotID")
	snapshot, ok := h.lookupGroupSnapshot(w, r, projectID, id)
	if !ok || !h.authorize(w, r, snapshot.ProjectID, groupSnapshotResetStatusPolicy) {
		return
	}
	status := domain.State(strings.ToLower(body.fields["status"].text))
	if err := h.service.ResetGroupSnapshot(id, status); err != nil {
		writeGroupSnapshotNotFound(w, id)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func writeGroupSnapshotNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "GroupSnapshot "+id+" could not be found.")
}
