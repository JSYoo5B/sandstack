package volume

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	transferCollection       = "os-volume-transfer"
	volumeTransferCollection = "volume-transfers"
)

var (
	errInvalidTransferObject = errors.New("expected one transfer object with a volume_id and an optional name")
	errInvalidAcceptObject   = errors.New("expected one accept object with an auth_key")
	integerAuthKey           = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
)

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
	volumeID, name, noSnapshots, err := parseCreateTransfer(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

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
			links = h.detailListLinks(r, r.URL.Query(), Path+projectLinkPath(r)+"/"+transferCollection,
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
	transfer, err := h.service.GetTransfer(projectID, transferID)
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
	transfer, err := h.service.GetTransfer(projectID, transferID)
	if err == nil && !h.authorize(w, r, transfer.ProjectID, transferDeletePolicy) {
		return
	}
	if err == nil {
		err = h.service.DeleteTransfer(projectID, transferID)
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
	authKey, err := parseAcceptTransfer(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	transferID := pathParam(r, "transferID")
	userID, ok := h.requestUser(w, r)
	if !ok || !h.authorize(w, r, projectID, transferAcceptPolicy) {
		return
	}
	transfer, err := h.service.AcceptTransfer(projectID, userID, transferID, authKey)
	var snapshotErr app.TransferAcceptSnapshotStateError
	switch {
	case errors.Is(err, app.ErrTransferNotFound):
		writeTransferNotFound(w, transferID)
	case errors.Is(err, app.ErrTransferAuthKey):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid auth key: Attempt to transfer "+transferID+" with invalid auth key.")
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid volume: Transfer "+transferID+": Volume expected in awaiting-transfer state.")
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

func writeTransferNotFound(w http.ResponseWriter, transferID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Transfer "+transferID+" could not be found.")
}

func parseCreateTransfer(data []byte) (string, *string, bool, error) {
	fields, err := readEnvelope(data, "transfer")
	if err != nil {
		return "", nil, false, errInvalidTransferObject
	}
	var volumeID string
	var name *string
	var noSnapshots bool
	for field, value := range fields {
		switch field {
		case "volume_id":
			if json.Unmarshal(value, &volumeID) != nil || !resourceUUID.MatchString(volumeID) {
				return "", nil, false, errors.New("transfer volume_id must be a UUID")
			}
		case "name":
			if json.Unmarshal(value, &name) != nil {
				return "", nil, false, errors.New("transfer name must be a string or null")
			}
			if name != nil {
				trimmed := strings.TrimSpace(*name)
				if trimmed == "" || utf8.RuneCountInString(trimmed) > maxVolumeTextLength {
					return "", nil, false, errors.New("transfer name must contain 1 to 255 characters after trimming")
				}
				name = &trimmed
			}
		case "no_snapshots":
			flag, ok := parseCinderBoolean(value)
			if !ok {
				return "", nil, false, errors.New("transfer no_snapshots must be a boolean")
			}
			noSnapshots = flag
		default:
			return "", nil, false, errInvalidTransferObject
		}
	}
	if volumeID == "" {
		return "", nil, false, errors.New("transfer volume_id must be a UUID")
	}
	return volumeID, name, noSnapshots, nil
}

func parseAcceptTransfer(data []byte) (string, error) {
	fields, err := readEnvelope(data, "accept")
	if err != nil || len(fields) != 1 || fields["auth_key"] == nil {
		return "", errInvalidAcceptObject
	}
	value := fields["auth_key"]
	var authKey string
	if string(value) != "null" && json.Unmarshal(value, &authKey) == nil {
		return authKey, nil
	}
	if text := string(value); integerAuthKey.MatchString(text) {
		return text, nil
	}
	return "", errors.New("transfer auth_key must be a string or an integer")
}
