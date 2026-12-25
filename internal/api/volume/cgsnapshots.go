package volume

import (
	"net/http"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type cgsnapshotSummary struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type cgsnapshotDetail struct {
	ID                 string  `json:"id"`
	ConsistencyGroupID string  `json:"consistencygroup_id"`
	Status             string  `json:"status"`
	CreatedAt          string  `json:"created_at"`
	Name               *string `json:"name"`
	Description        *string `json:"description"`
}

func describeCgsnapshot(snapshot domain.GroupSnapshot) cgsnapshotDetail {
	return cgsnapshotDetail{
		ID: snapshot.ID, ConsistencyGroupID: snapshot.GroupID, Status: string(snapshot.State),
		CreatedAt: snapshot.CreatedAt.UTC().Format(timestampLayout), Name: nullableString(snapshot.Name),
		Description: nullableString(snapshot.Description),
	}
}

func (h handler) listCgsnapshots(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !h.authorize(w, r, projectID, groupSnapshotGetAllPolicy) {
			return
		}
		if refuseUndecodableQuery(w, r) {
			return
		}
		params := orderedQuery(r.URL.RawQuery)
		var window []queryParam
		if value, ok := messageQueryParam(params, "limit"); ok {
			if _, err := parseLimitParam(value); err != nil {
				writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
				return
			}
			window = append(window, queryParam{key: "limit", value: value})
		}
		if value, ok := messageQueryParam(params, "offset"); ok {
			if _, err := parseVolumeListOffset(value); err != nil {
				writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
				return
			}
			window = append(window, queryParam{key: "offset", value: value})
		}
		page, _ := pageByColumns(window, nil, h.service.GroupSnapshots(projectID, false), h.service.GroupSnapshot,
			groupSnapshotColumn,
			func(snapshot domain.GroupSnapshot) time.Time { return snapshot.CreatedAt })
		if !detail {
			summaries := make([]cgsnapshotSummary, len(page))
			for i, snapshot := range page {
				summaries[i] = cgsnapshotSummary{ID: snapshot.ID, Name: nullableString(snapshot.Name)}
			}
			writeJSON(w, http.StatusOK, map[string][]cgsnapshotSummary{"cgsnapshots": summaries})
			return
		}
		details := make([]cgsnapshotDetail, len(page))
		for i, snapshot := range page {
			details[i] = describeCgsnapshot(snapshot)
		}
		writeJSON(w, http.StatusOK, map[string][]cgsnapshotDetail{"cgsnapshots": details})
	}
}

func (h handler) createCgsnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, cgsnapshotCreateSchema)
	if !ok {
		return
	}
	fields := body.fields["cgsnapshot"].fields
	group, ok := h.lookupGroup(w, r, projectID, fields["consistencygroup_id"].text)
	if !ok {
		return
	}
	created, ok := h.takeGroupSnapshot(w, r, projectID, group,
		strippedText(fields["name"]), strippedText(fields["description"]))
	if ok {
		writeJSON(w, http.StatusAccepted, map[string]cgsnapshotSummary{
			"cgsnapshot": {ID: created.ID, Name: nullableString(created.Name)},
		})
	}
}

func (h handler) showCgsnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	if snapshot, ok := h.lookupGroupSnapshot(w, r, projectID, pathParam(r, "cgsnapshotID")); ok {
		writeJSON(w, http.StatusOK, map[string]cgsnapshotDetail{"cgsnapshot": describeCgsnapshot(snapshot)})
	}
}

func (h handler) deleteCgsnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	if snapshot, ok := h.lookupGroupSnapshot(w, r, projectID, pathParam(r, "cgsnapshotID")); ok {
		h.removeGroupSnapshot(w, r, snapshot, "Failed to delete the cgsnapshot")
	}
}
