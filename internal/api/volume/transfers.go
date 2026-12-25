package volume

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	transferCollection       = "os-volume-transfer"
	volumeTransferCollection = "volume-transfers"
)

var ()

type transferSummaryBody struct {
	ID       string       `json:"id"`
	VolumeID string       `json:"volume_id"`
	Name     *string      `json:"name"`
	Links    []volumeLink `json:"links"`
}

type transferDetailBody struct {
	ID        string       `json:"id"`
	CreatedAt string       `json:"created_at"`
	Name      *string      `json:"name"`
	VolumeID  string       `json:"volume_id"`
	Links     []volumeLink `json:"links"`
	*transferSnapshotFields
	*transferHistoryFields
}

type transferCreatedBody struct {
	ID        string       `json:"id"`
	CreatedAt string       `json:"created_at"`
	Name      *string      `json:"name"`
	VolumeID  string       `json:"volume_id"`
	AuthKey   string       `json:"auth_key"`
	Links     []volumeLink `json:"links"`
	*transferSnapshotFields
	*transferHistoryFields
}

type transferSnapshotFields struct {
	NoSnapshots bool `json:"no_snapshots"`
}

type transferHistoryFields struct {
	SourceProjectID      string  `json:"source_project_id"`
	DestinationProjectID *string `json:"destination_project_id"`
	Accepted             bool    `json:"accepted"`
}

func describeTransferFields(version Version, transfer domain.Transfer) (*transferSnapshotFields, *transferHistoryFields) {
	var snapshots *transferSnapshotFields
	var history *transferHistoryFields
	if version.AtLeast(3, 55) {
		snapshots = &transferSnapshotFields{NoSnapshots: transfer.NoSnapshots}
	}
	if version.AtLeast(3, 57) {
		history = &transferHistoryFields{SourceProjectID: transfer.ProjectID}
	}
	return snapshots, history
}

func (h handler) transferLinks(r *http.Request, transferID string) []volumeLink {
	resourcePath := projectLinkPath(r) + "/" + transferCollection + "/" + transferID
	return []volumeLink{
		{Href: h.endpointURL(r, Path+resourcePath), Rel: "self"},
		{Href: h.endpointURL(r, serviceRoot+resourcePath), Rel: "bookmark"},
	}
}

func (h handler) describeTransferSummary(r *http.Request, projectID string, transfer domain.Transfer) transferSummaryBody {
	return transferSummaryBody{
		ID:       transfer.ID,
		VolumeID: transfer.VolumeID,
		Name:     describeNullableText(transfer.Name),
		Links:    h.transferLinks(r, transfer.ID),
	}
}

func (h handler) describeTransferDetail(r *http.Request, projectID string, transfer domain.Transfer) transferDetailBody {
	snapshots, history := describeTransferFields(volumeVersion(r), transfer)
	return transferDetailBody{
		ID:        transfer.ID,
		CreatedAt: transfer.CreatedAt.UTC().Format(timestampLayout),
		Name:      describeNullableText(transfer.Name),
		VolumeID:  transfer.VolumeID,
		Links:     h.transferLinks(r, transfer.ID),

		transferSnapshotFields: snapshots,
		transferHistoryFields:  history,
	}
}

// createTransfer serves the volume-transfers resource when current is true, and
// otherwise the legacy controller, which takes neither no_snapshots nor encrypted volumes.
func (h handler) createTransfer(current bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		h.createVolumeTransfer(w, r, projectID, current)
	}
}

func (h handler) createVolumeTransfer(w http.ResponseWriter, r *http.Request, projectID string, current bool) {
	data, ok := readJSONBody(w, r, "transfer")
	if !ok {
		return
	}
	schema := transferCreateSchema
	if current && volumeVersion(r).AtLeast(3, 55) {
		schema = transferCreateV355Schema
	}
	if !checkRequestSchema(w, data, schema) {
		return
	}
	volumeID, name, noSnapshots := parseCreateTransfer(data)
	projectID = h.adminOwnerProject(r, projectID, volumeID, h.service.VolumeProject)
	if !h.guardVolume(w, r, projectID, volumeID, transferCreatePolicy) {
		return
	}
	created, err := h.service.CreateTransfer(
		projectID, volumeID, name, noSnapshots, current && volumeVersion(r).AtLeast(3, 70))
	var snapshotErr app.TransferSnapshotStateError
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case errors.Is(err, app.ErrTransferVolumeState), errors.Is(err, app.ErrTransferEncrypted),
		errors.Is(err, app.ErrTransferEncryptedSnapshots):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case errors.As(err, &snapshotErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid snapshot: "+snapshotErr.Error())
	case writeQuotaFault(w, err, app.VolumeSizeQuotaKind):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create the transfer.")
	default:
		transfer := created.Transfer
		snapshots, history := describeTransferFields(volumeVersion(r), transfer)
		writeJSON(w, http.StatusAccepted, struct {
			Transfer transferCreatedBody `json:"transfer"`
		}{Transfer: transferCreatedBody{
			ID:        transfer.ID,
			CreatedAt: transfer.CreatedAt.UTC().Format(timestampLayout),
			Name:      describeNullableText(transfer.Name),
			VolumeID:  transfer.VolumeID,
			AuthKey:   created.AuthKey,
			Links:     h.transferLinks(r, transfer.ID),

			transferSnapshotFields: snapshots,
			transferHistoryFields:  history,
		}})
	}
}

func (h handler) listTransfers(detail, current bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		paged := current && volumeVersion(r).AtLeast(3, 59)
		if refuseUndecodableQuery(w, r) {
			return
		}
		query, err := parseTransferListQuery(r.URL.RawQuery, paged)
		if err != nil && paged {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		if !h.authorize(w, r, projectID, transferGetAllPolicy) {
			return
		}
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		query.options.Admin = h.isAdmin(r)
		query.options.AllProjects = query.options.AllProjects && query.options.Admin
		listed, err := h.service.ListTransferPage(projectID, query.options)
		switch {
		case errors.Is(err, app.ErrTransferNotFound):
			writeTransferNotFound(w, *query.options.Marker)
			return
		case errors.Is(err, app.ErrInvalidSortKey), errors.Is(err, app.ErrInvalidSortDirection):
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+err.Error())
			return
		case errors.Is(err, app.ErrUnsupportedTransferSortKey):
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		case err != nil:
			writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list the transfers.")
			return
		}
		pageLimit := query.pageLimit
		if pageLimit == 0 {
			pageLimit = maxDetailPageLimit
		}
		transfers := listed[min(query.pageOffset, len(listed)):]
		transfers = transfers[:min(pageLimit, len(transfers))]
		bodies := make([]any, len(transfers))
		for i, transfer := range transfers {
			if detail {
				bodies[i] = h.describeTransferDetail(r, projectID, transfer)
			} else {
				bodies[i] = h.describeTransferSummary(r, projectID, transfer)
			}
		}
		var links []volumeLink
		if len(transfers) > 0 && query.pageLimit <= len(listed) {
			links = h.detailListLinks(r, webob.Query(r.URL.RawQuery), Path+projectLinkPath(r)+"/"+transferCollection,
				transfers[len(transfers)-1].ID)
		}
		writeJSON(w, http.StatusOK, struct {
			Transfers []any        `json:"transfers"`
			Links     []volumeLink `json:"transfers_links,omitempty"`
		}{Transfers: bodies, Links: links})
	}
}

func (h handler) showTransfer(w http.ResponseWriter, r *http.Request, projectID string) {
	transferID := pathParam(r, "transferID")
	if !h.authorize(w, r, projectID, transferGetPolicy) {
		return
	}
	transfer, err := h.service.GetTransfer(h.transferProject(r, projectID), transferID)
	switch {
	case errors.Is(err, app.ErrTransferNotFound):
		writeTransferNotFound(w, transferID)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the transfer.")
	default:
		writeJSON(w, http.StatusOK, struct {
			Transfer transferDetailBody `json:"transfer"`
		}{Transfer: h.describeTransferDetail(r, projectID, transfer)})
	}
}

func (h handler) deleteTransfer(w http.ResponseWriter, r *http.Request, projectID string) {
	var firstByte [1]byte
	if _, err := io.ReadFull(r.Body, firstByte[:]); err != io.EOF {
		writeFault(w, http.StatusBadRequest, "badRequest", "Transfer deletion requires an empty request body.")
		return
	}

	transferID := pathParam(r, "transferID")
	owner := h.transferProject(r, projectID)
	transfer, err := h.service.GetTransfer(owner, transferID)
	if err == nil && !h.authorize(w, r, transfer.ProjectID, transferDeletePolicy) {
		return
	}
	if err == nil {
		err = h.service.DeleteTransfer(owner, transferID)
	}
	switch {
	case errors.Is(err, app.ErrTransferNotFound):
		writeTransferNotFound(w, transferID)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to delete the transfer.")
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) acceptTransfer(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "accept")
	if !ok {
		return
	}
	if !checkRequestSchema(w, data, transferAcceptSchema) {
		return
	}
	authKey := parseAcceptTransfer(data)

	transferID := pathParam(r, "transferID")
	userID, ok := h.requestUser(w, r)
	if !ok || !h.authorize(w, r, projectID, transferAcceptPolicy) {
		return
	}
	transfer, err := h.service.AcceptTransfer(projectID, userID, transferID, authKey, h.isAdmin(r))
	var snapshotErr app.TransferAcceptSnapshotStateError
	var stateErr app.TransferAcceptVolumeStateError
	var hiddenType app.HiddenVolumeTypeError
	switch {
	case errors.As(err, &hiddenType):
		writeVolumeTypeIDNotFound(w, hiddenType.ID)
	case errors.Is(err, app.ErrTransferNotFound):
		writeTransferNotFound(w, transferID)
	case errors.Is(err, app.ErrTransferAuthKey):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid auth key: Attempt to transfer "+transferID+" with invalid auth key.")
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+stateErr.Error())
	case errors.As(err, &snapshotErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid snapshot: "+snapshotErr.Error())
	case writeQuotaFault(w, err, app.VolumeSizeQuotaKind):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to accept the transfer.")
	default:
		writeJSON(w, http.StatusAccepted, struct {
			Transfer transferSummaryBody `json:"transfer"`
		}{Transfer: h.describeTransferSummary(r, projectID, transfer)})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6768-L6787
func (h handler) transferProject(r *http.Request, projectID string) string {
	if h.isAdmin(r) {
		return ""
	}
	return projectID
}

func writeTransferNotFound(w http.ResponseWriter, transferID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Transfer "+transferID+" could not be found.")
}

func parseCreateTransfer(data []byte) (string, *string, bool) {
	fields, _ := readEnvelope(data, "transfer")
	var volumeID string
	var name *string
	_ = json.Unmarshal(fields["volume_id"], &volumeID)
	_ = json.Unmarshal(fields["name"], &name)
	noSnapshots, _ := parseCinderBoolean(fields["no_snapshots"])
	return volumeID, trimText(name), noSnapshots
}

func parseAcceptTransfer(data []byte) string {
	fields, _ := readEnvelope(data, "accept")
	var authKey string
	if json.Unmarshal(fields["auth_key"], &authKey) != nil {
		return string(fields["auth_key"])
	}
	return authKey
}
