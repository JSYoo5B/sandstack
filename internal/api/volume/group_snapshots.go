package volume

import (
	"net/http"

	"github.com/go-chi/chi/v5"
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

func (h handler) registerGroupSnapshotRoutes(router chi.Router) {
	router.Get(groupSnapshotsPath, h.withProject(fromVersion(3, 14, h.listGroupSnapshots)))
	router.Get(groupSnapshotsPath+"/detail", h.withProject(fromVersion(3, 14, h.listGroupSnapshots)))
	router.Post(groupSnapshotsPath, h.withProject(h.createGroupSnapshot))
	router.Get(groupSnapshotPath, h.withProject(fromVersion(3, 14, findGroupSnapshot)))
	router.Delete(groupSnapshotPath, h.withProject(fromVersion(3, 14, findGroupSnapshot)))
	router.Post(groupSnapshotPath+"/action", h.withProject(groupSnapshotAction))
}

func (h handler) listGroupSnapshots(w http.ResponseWriter, r *http.Request, projectID string) {
	version := volumeVersion(r)
	if version.AtLeast(3, 29) {
		fault := checkGroupListQuery(orderedQuery(r.URL.RawQuery), version, groupSnapshotList)
		if fault != nil {
			writeFault(w, fault.status, fault.kind, fault.message)
			return
		}
	}
	if !h.authorize(w, r, projectID, groupSnapshotGetAllPolicy) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]struct{}{"group_snapshots": {}})
}

func findGroupSnapshot(w http.ResponseWriter, r *http.Request, _ string) {
	writeGroupSnapshotNotFound(w, pathParam(r, "groupSnapshotID"))
}

func (h handler) createGroupSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := checkGroupBody(w, r, 3, 14, groupSnapshotCreateSchema)
	if ok {
		if _, found := h.genericGroup(w, r, projectID, body.fields["group_snapshot"].fields["group_id"].text); found {
			writeUnsupportedGroupCopy(w)
		}
	}
}

func groupSnapshotAction(w http.ResponseWriter, r *http.Request, _ string) {
	if _, _, ok := checkGroupAction(w, r, groupSnapshotActions, false); ok {
		writeGroupSnapshotNotFound(w, pathParam(r, "groupSnapshotID"))
	}
}

func writeGroupSnapshotNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "GroupSnapshot "+id+" could not be found.")
}
