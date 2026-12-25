package volume

import (
	"errors"
	"io"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type snapshotBody struct {
	ID          string            `json:"id"`
	VolumeID    string            `json:"volume_id"`
	Name        *string           `json:"name"`
	Description *string           `json:"description"`
	Size        int               `json:"size"`
	Status      string            `json:"status"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   *string           `json:"updated_at"`
	Metadata    map[string]string `json:"metadata"`
}

type snapshotGroupFields struct {
	GroupSnapshotID *string `json:"group_snapshot_id"`
}

type snapshotUserFields struct {
	UserID *string `json:"user_id"`
}

type snapshotQuotaFields struct {
	ConsumesQuota bool `json:"consumes_quota"`
}

type snapshotView struct {
	snapshotBody
	*snapshotGroupFields
	*snapshotUserFields
	*snapshotQuotaFields
}

type snapshotExtendedFields struct {
	ProjectID string `json:"os-extended-snapshot-attributes:project_id"`
	Progress  string `json:"os-extended-snapshot-attributes:progress"`
}

type snapshotDetailBody struct {
	snapshotView
	*snapshotExtendedFields
}

type snapshotResponse struct {
	Snapshot snapshotView `json:"snapshot"`
}

func describeSnapshot(snapshot domain.Snapshot) snapshotBody {
	return snapshotBody{
		ID:          snapshot.ID,
		VolumeID:    snapshot.VolumeID,
		Name:        describeNullableText(snapshot.Name),
		Description: describeNullableText(snapshot.Description),
		Size:        snapshot.Size,
		Status:      string(snapshot.State),
		CreatedAt:   snapshot.CreatedAt.UTC().Format(timestampLayout),
		UpdatedAt:   optionalTimestamp(snapshot.UpdatedAt),
		Metadata:    snapshot.Metadata,
	}
}

func describeSnapshotView(snapshot domain.Snapshot, version Version) snapshotView {
	view := snapshotView{snapshotBody: describeSnapshot(snapshot)}
	if version.AtLeast(3, 14) {
		view.snapshotGroupFields = &snapshotGroupFields{GroupSnapshotID: describeNullableText(domain.NullableText{
			Value: snapshot.GroupSnapshotID, Valid: snapshot.GroupSnapshotID != "",
		})}
	}
	if version.AtLeast(3, 41) {
		view.snapshotUserFields = &snapshotUserFields{UserID: describeNullableText(domain.NullableText{
			Value: snapshot.UserID, Valid: snapshot.UserID != "",
		})}
	}
	if version.AtLeast(3, 65) {
		view.snapshotQuotaFields = &snapshotQuotaFields{ConsumesQuota: true}
	}
	return view
}

func describeSnapshotDetail(snapshot domain.Snapshot, version Version, extended bool) snapshotDetailBody {
	body := snapshotDetailBody{snapshotView: describeSnapshotView(snapshot, version)}
	if !extended {
		return body
	}
	progress := "0%"
	if snapshot.State == domain.StateAvailable {
		progress = "100%"
	}
	if snapshot.Progress != "" {
		progress = snapshot.Progress
	}
	body.snapshotExtendedFields = &snapshotExtendedFields{ProjectID: snapshot.ProjectID, Progress: progress}
	return body
}

func (h handler) extendedSnapshots(r *http.Request) bool {
	return h.allowed(r, credentialsOf(r).ProjectID, snapshotExtendedPolicy)
}

func (h handler) createSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "snapshot")
	if !ok {
		return
	}
	if !checkRequestSchema(w, data, snapshotCreateSchema) {
		return
	}
	params, err := parseCreateSnapshot(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	userID, ok := h.requestUser(w, r)
	if !ok {
		return
	}
	owner := h.adminOwnerProject(r, projectID, params.volumeID, h.service.VolumeProject)
	if !h.guardVolume(w, r, owner, params.volumeID, volumeGetPolicy) {
		return
	}
	inUseAllowed := volumeVersion(r).AtLeast(3, 66)
	if inUseAllowed && params.forceSet && !params.force {
		writeFault(w, http.StatusBadRequest, "badRequest", snapshotInUseFlagMessage)
		return
	}
	if !h.guardVolume(w, r, owner, params.volumeID, snapshotCreatePolicy) {
		return
	}

	snapshot, err := h.service.CreateSnapshot(projectID, params.volumeID, app.SnapshotCreateOptions{
		UserID:           userID,
		Name:             params.name,
		Description:      params.description,
		EmptyName:        params.named && params.name == "",
		EmptyDescription: params.described && params.description == "",
		Force:            params.force || inUseAllowed,
		Metadata:         params.metadata,
		RequestID:        w.Header().Get("X-Openstack-Request-Id"),
		Admin:            h.isAdmin(r),
	})
	var hiddenType app.HiddenVolumeTypeError
	switch {
	case errors.As(err, &hiddenType):
		writeVolumeTypeIDNotFound(w, hiddenType.ID)
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, params.volumeID)
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", snapshotSourceStateMessage(err))
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the snapshot.")
	default:
		writeJSON(w, http.StatusAccepted, snapshotResponse{Snapshot: describeSnapshotView(snapshot, volumeVersion(r))})
	}
}

func (h handler) listSnapshots(detailed bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if refuseUndecodableQuery(w, r) {
			return
		}
		query, err := webob.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "The snapshot list query is malformed.")
			return
		}
		options, err := parseDetailListQuery(r.URL.RawQuery, "snapshot", volumeVersion(r), h.isAdmin(r))
		if err != nil {
			writeListQueryFault(w, err)
			return
		}
		if !h.authorize(w, r, projectID, snapshotGetAllPolicy) {
			return
		}
		allProjects, err := options.allProjects("snapshot")
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		options.scopeToProjects("snapshot", allProjects)
		page, err := h.service.ListSnapshotsPage(projectID, app.SnapshotPageOptions{
			Filter: options.snapshotFilter, AllProjects: allProjects, Admin: h.isAdmin(r),
			Marker: options.marker, Limit: options.limit, Offset: options.offset, Sort: options.sort,
		})
		if errors.Is(err, app.ErrInvalidSortKey) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: Invalid sort key")
			return
		}
		if errors.Is(err, app.ErrSnapshotNotFound) {
			writeSnapshotNotFound(w, *options.marker)
			return
		}
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list snapshots.")
			return
		}
		count, err := h.countSnapshots(projectID, options, allProjects)
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list snapshots.")
			return
		}
		next := countedNextMarker(options, page.NextMarker, count, page.Snapshots,
			func(item domain.Snapshot) string { return item.ID })
		path := Path + projectLinkPath(r) + "/snapshots"
		if !detailed {
			response := struct {
				Snapshots []snapshotBody `json:"snapshots"`
				Links     []volumeLink   `json:"snapshots_links,omitempty"`
				Count     *int           `json:"count,omitempty"`
			}{
				Snapshots: make([]snapshotBody, len(page.Snapshots)),
				Links:     h.detailListLinks(r, query, path, next),
				Count:     count,
			}
			for i, snapshot := range page.Snapshots {
				response.Snapshots[i] = describeSnapshot(snapshot)
			}
			writeJSON(w, http.StatusOK, response)
			return
		}
		response := struct {
			Snapshots []snapshotDetailBody `json:"snapshots"`
			Links     []volumeLink         `json:"snapshots_links,omitempty"`
			Count     *int                 `json:"count,omitempty"`
		}{
			Snapshots: make([]snapshotDetailBody, len(page.Snapshots)),
			Links:     h.detailListLinks(r, query, path+"/detail", next),
			Count:     count,
		}
		extended := h.extendedSnapshots(r)
		for i, snapshot := range page.Snapshots {
			response.Snapshots[i] = describeSnapshotDetail(snapshot, volumeVersion(r), extended)
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func (h handler) showSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	snapshotID := pathParam(r, "snapshotID")
	if !h.guardSnapshot(w, r, projectID, snapshotID, snapshotGetPolicy) {
		return
	}
	snapshot, err := h.service.GetSnapshotDetail(projectID, snapshotID)
	switch {
	case errors.Is(err, app.ErrSnapshotDetailUnavailable):
		writeFault(w, http.StatusServiceUnavailable, "serviceUnavailable", "Snapshot details are temporarily unavailable.")
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the snapshot.")
	default:
		writeJSON(w, http.StatusOK, struct {
			Snapshot snapshotDetailBody `json:"snapshot"`
		}{Snapshot: describeSnapshotDetail(snapshot, volumeVersion(r), h.extendedSnapshots(r))})
	}
}

func (h handler) deleteSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	var firstByte [1]byte
	if _, err := io.ReadFull(r.Body, firstByte[:]); err != io.EOF {
		writeFault(w, http.StatusBadRequest, "badRequest", "Snapshot deletion requires an empty request body.")
		return
	}
	if !h.guardSnapshot(w, r, projectID, pathParam(r, "snapshotID"), snapshotGetPolicy, snapshotDeletePolicy) {
		return
	}

	err := h.service.DeleteSnapshot(projectID, pathParam(r, "snapshotID"))
	switch {
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, pathParam(r, "snapshotID"))
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrSnapshotInGroup), errors.Is(err, app.ErrSnapshotStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", snapshotInGroupMessage)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the snapshot.")
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

const snapshotInUseFlagMessage = "Since microversion 3.66 the 'force' flag is invalid for this request.  " +
	"For backward compatability, however, when the 'force' flag is passed with a value evaluating to True, " +
	"it is silently ignored."

func snapshotSourceStateMessage(err error) string {
	var stateErr app.SnapshotSourceStateError
	if !errors.As(err, &stateErr) {
		return "Invalid volume: The source volume state does not permit a snapshot."
	}
	if stateErr.Refusal != "" {
		return "Invalid volume: " + stateErr.Refusal
	}
	allowed := "available"
	if stateErr.Force {
		allowed = "available, in-use"
	}
	return "Invalid volume: Volume " + stateErr.VolumeID + " status must be " + allowed +
		", but current status is: " + string(stateErr.State) + "."
}
