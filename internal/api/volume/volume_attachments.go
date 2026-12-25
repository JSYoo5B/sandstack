package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	attachmentsPath          = projectPath + "/attachments"
	attachmentPath           = attachmentsPath + "/{attachmentID}"
	attachmentKey            = "attachment"
	completeAttachmentAction = "os-complete"
	malformedRequestBody     = "Malformed request body"

	updateAttachmentFailedMessage = "Unable to update the attachment."
)

var legacyAttachmentFilters = []string{"volume_id", "status", "instance_id", "attach_status"}

type attachmentSummaryBody struct {
	ID       string  `json:"id"`
	Status   string  `json:"status"`
	Instance *string `json:"instance"`
	VolumeID string  `json:"volume_id"`
}

type attachmentDetailBody struct {
	attachmentSummaryBody
	AttachedAt     string         `json:"attached_at"`
	DetachedAt     string         `json:"detached_at"`
	AttachMode     *string        `json:"attach_mode"`
	ConnectionInfo map[string]any `json:"connection_info"`
}

func (h handler) registerAttachmentRoutes(router chi.Router) {
	router.Get(attachmentsPath, h.withProject(fromVersion(3, 27, h.listAttachments(false))))
	router.Get(attachmentsPath+"/detail", h.withProject(fromVersion(3, 27, h.listAttachments(true))))
	router.Get(attachmentsPath+"/summary", h.withProject(fromVersion(3, 27, writeResourceNotFound)))
	router.Post(attachmentsPath, h.withProject(fromVersion(3, 27, h.createAttachment)))
	router.Get(attachmentPath, h.withProject(fromVersion(3, 27, h.asAttachmentOwner(h.showAttachment))))
	router.Put(attachmentPath, h.withProject(fromVersion(3, 27, h.asAttachmentOwner(h.updateAttachment))))
	router.Delete(attachmentPath, h.withProject(fromVersion(3, 27, h.asAttachmentOwner(h.deleteAttachment))))
	router.Post(attachmentPath+"/action", h.withProject(fromVersion(3, 27, h.asAttachmentOwner(h.attachmentAction))))
}

func writeResourceNotFound(w http.ResponseWriter, _ *http.Request, _ string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundMessage)
}

func (h handler) listAttachments(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if refuseUndecodableQuery(w, r) {
			return
		}
		options, fault := parseAttachmentListQuery(orderedQuery(r.URL.RawQuery), volumeVersion(r), h.isAdmin(r))
		if fault != nil {
			writeFault(w, fault.status, fault.kind, fault.message)
			return
		}
		records, err := h.service.ListProjectAttachments(projectID, options)
		if err != nil {
			writeAttachmentError(w, err)
			return
		}
		if detail {
			bodies := make([]attachmentDetailBody, 0, len(records))
			for _, record := range records {
				bodies = append(bodies, describeAttachmentDetail(record))
			}
			writeJSON(w, http.StatusOK, map[string][]attachmentDetailBody{"attachments": bodies})
			return
		}
		writeJSON(w, http.StatusOK, map[string][]attachmentSummaryBody{"attachments": describeAttachmentSummaries(records)})
	}
}

func (h handler) createAttachment(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, attachmentKey)
	if !ok || !requireBody(w, data) {
		return
	}
	request, message := parseAttachmentCreate(data, volumeVersion(r))
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	if request.Connector != nil {
		request.Connector.ProjectID = credentialsOf(r).ProjectID
		request.Connector.RequestID = w.Header().Get("X-Openstack-Request-Id")
	}
	projectID = h.adminOwnerProject(r, projectID, request.VolumeID, h.service.VolumeProject)
	if !h.guardVolume(w, r, projectID, request.VolumeID, attachmentCreatePolicy) {
		return
	}
	request.AuthorizeBootable = func() error {
		return h.authorizeAll(r, projectID, multiattachBootablePolicy)
	}
	attachment, err := h.service.CreateAttachment(projectID, request)
	if errors.Is(err, app.ErrVolumeNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+request.VolumeID+" could not be found.")
		return
	}
	var stateErr app.AttachmentErrorStateError
	var reserveErr app.AttachmentReserveError
	var refusal app.PolicyError
	switch {
	case errors.As(err, &refusal):
		writePolicyRefusal(w, refusal.Action)
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]attachmentDetailBody{attachmentKey: describeAttachmentDetail(attachment)})
	case errors.As(err, &stateErr), errors.As(err, &reserveErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to create attachment for volume.")
	}
}

func (h handler) showAttachment(w http.ResponseWriter, r *http.Request, projectID string) {
	attachment, err := h.service.ShowAttachment(projectID, pathParam(r, "attachmentID"))
	if err != nil {
		writeAttachmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]attachmentDetailBody{attachmentKey: describeAttachmentDetail(attachment)})
}

func (h handler) updateAttachment(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, attachmentKey)
	if !ok || !requireBody(w, data) {
		return
	}
	connector, message := parseAttachmentUpdate(data)
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	if _, err := h.service.ShowAttachment(projectID, pathParam(r, "attachmentID")); err == nil && !connector.HasHost {
		writeFault(w, http.StatusInternalServerError, "computeFault", updateAttachmentFailedMessage)
		return
	}
	if !h.guardAttachment(w, r, projectID, attachmentUpdatePolicy) {
		return
	}
	connector.ProjectID = credentialsOf(r).ProjectID
	connector.RequestID = w.Header().Get("X-Openstack-Request-Id")
	attachment, err := h.service.UpdateAttachment(projectID, pathParam(r, "attachmentID"), connector)
	var stateErr app.AttachmentErrorStateError
	var duplicate app.DuplicateConnectorsError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]attachmentDetailBody{attachmentKey: describeAttachmentDetail(attachment)})
	case errors.As(err, &stateErr), errors.As(err, &duplicate):
		writeFault(w, http.StatusConflict, "conflictingRequest", "Resource conflict: "+err.Error())
	case errors.Is(err, app.ErrConnectionOptions):
		writeFault(w, http.StatusInternalServerError, "computeFault", updateAttachmentFailedMessage)
	default:
		writeAttachmentError(w, err)
	}
}

func (h handler) deleteAttachment(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.guardAttachment(w, r, projectID, attachmentDeletePolicy) {
		return
	}
	remaining, err := h.service.DeleteAttachmentFrom(requestSource(r), projectID, pathParam(r, "attachmentID"))
	if err != nil {
		writeAttachmentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]attachmentSummaryBody{"attachments": describeAttachmentSummaries(remaining)})
}

func (h handler) attachmentAction(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "attachment action")
	if !ok {
		return
	}
	if data == nil {
		writeNoSuchAction(w, "None")
		return
	}
	action, status := peekAction(data)
	switch {
	case status == http.StatusNotFound:
		writeResourceNotFound(w, r, projectID)
		return
	case status != http.StatusOK:
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestBody)
		return
	case action != completeAttachmentAction:
		writeNoSuchAction(w, action)
		return
	case !versionAllows(w, r, 3, 44):
		return
	case !h.guardAttachment(w, r, projectID, attachmentCompletePolicy):
		return
	}
	if err := h.service.CompleteAttachment(projectID, pathParam(r, "attachmentID")); err != nil {
		writeAttachmentError(w, err)
		return
	}
	writeEmptyJSON(w, http.StatusNoContent)
}

func (h handler) guardAttachment(w http.ResponseWriter, r *http.Request, projectID, action string) bool {
	if _, err := h.service.ShowAttachment(projectID, pathParam(r, "attachmentID")); err != nil {
		writeAttachmentError(w, err)
		return false
	}
	return h.authorize(w, r, projectID, action)
}

func writeNoSuchAction(w http.ResponseWriter, action string) {
	writeFault(w, http.StatusBadRequest, "badRequest",
		"There is no such action: "+action+". Verify the request body and Content-Type header and try again.")
}

func checkActionPeek(w http.ResponseWriter, r *http.Request, projectID string, data []byte) bool {
	if data == nil {
		writeNoSuchAction(w, "None")
		return false
	}
	if _, status := peekAction(data); status == http.StatusNotFound {
		writeResourceNotFound(w, r, projectID)
		return false
	}
	return true
}

func peekAction(data []byte) (string, int) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var decoded any
	if decoder.Decode(&decoded) != nil || decoder.More() {
		return "", http.StatusBadRequest
	}
	length := -1
	switch value := decoded.(type) {
	case map[string]any:
		if len(value) != 1 {
			return "", http.StatusBadRequest
		}
		for key := range value {
			return key, http.StatusOK
		}
	case []any:
		length = len(value)
	case string:
		length = utf8.RuneCountInString(value)
	}
	if length == -1 || length == 1 {
		return "", http.StatusNotFound
	}
	return "", http.StatusBadRequest
}

func writeAttachmentError(w http.ResponseWriter, err error) {
	var notFound app.AttachmentNotFoundError
	var computeErr app.ComputeAttachmentError
	var stateErr app.ActionStateError
	switch {
	case errors.As(err, &notFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", notFound.Error())
	case errors.As(err, &computeErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", "ConflictNovaUsingAttachment: "+computeErr.Error())
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+stateErr.Error())
	case errors.Is(err, app.ErrInvalidSortKey), errors.Is(err, app.ErrInvalidSortDirection):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the volume attachment.")
	}
}

func parseAttachmentListQuery(
	params []queryParam, version Version, admin bool,
) (app.AttachmentListOptions, *messageFault) {
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return app.AttachmentListOptions{}, fault
	}
	options := app.AttachmentListOptions{
		SortKeys: sortKeys, SortDirs: sortDirs, Limit: maxDetailPageLimit, Admin: admin,
	}
	if limit, ok := messageQueryParam(params, "limit"); ok {
		canonical, valid := integers.Parse(limit)
		if !valid {
			return app.AttachmentListOptions{}, badMessageQuery("limit param must be an integer")
		}
		if strings.HasPrefix(canonical, "-") {
			return app.AttachmentListOptions{}, badMessageQuery("limit param must be positive")
		}
		if value, err := strconv.Atoi(canonical); err == nil && value < maxDetailPageLimit {
			options.Limit = value
		}
	}
	if marker, ok := messageQueryParam(params, "marker"); ok {
		options.Marker = &marker
	}
	if offset, ok := messageQueryParam(params, "offset"); ok {
		value, err := parseVolumeListOffset(offset)
		if err != nil {
			return app.AttachmentListOptions{}, badMessageQuery(err.Error())
		}
		options.Offset = value
	}
	filters := generalFilters(params)
	if version.AtLeast(3, 31) {
		var err error
		if filters, err = checkFilterKeys(filters, attachmentKey, admin); err != nil {
			return app.AttachmentListOptions{}, badMessageQuery(err.Error())
		}
	} else if !admin {
		filters = slices.DeleteFunc(filters, func(param queryParam) bool {
			return !slices.Contains(legacyAttachmentFilters, param.key)
		})
	}
	options.Filters = make(map[string]string, len(filters))
	for _, param := range filters {
		options.Filters[param.key] = param.value
	}
	if admin {
		if _, ok := options.Filters["all_tenants"]; ok {
			options.AllProjects = true
			delete(options.Filters, "all_tenants")
			if projectID, ok := options.Filters["project_id"]; ok && projectID != "" {
				options.ProjectID = &projectID
			}
		}
		delete(options.Filters, "project_id")
	}
	if instanceID := options.Filters["instance_id"]; instanceID != "" {
		delete(options.Filters, "instance_id")
		options.Filters["instance_uuid"] = instanceID
	}
	return options, nil
}

func parseAttachmentCreate(data []byte, version Version) (app.AttachmentCreateRequest, string) {
	fields, message := attachmentEnvelope(data)
	if message != "" {
		return app.AttachmentCreateRequest{}, message
	}
	raw := fields[attachmentKey]
	attachment, _ := jsonObject(raw)
	var request app.AttachmentCreateRequest
	if value, present := attachment["instance_uuid"]; present {
		instance, message := attachmentUUID("instance_uuid", value)
		if message != "" {
			return app.AttachmentCreateRequest{}, message
		}
		request.InstanceUUID = instance
	}
	if value, present := attachment["connector"]; present {
		connector, isObject := jsonObject(value)
		if !isObject && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return app.AttachmentCreateRequest{}, invalidActionInput("connector", value,
				pythonRepr(value)+" is not of type 'object', 'null'")
		}
		if len(connector) > 0 {
			parsed := parseAttachmentConnector(connector)
			request.Connector = &parsed
		}
	}
	if value, present := attachment["volume_uuid"]; present {
		volumeID, message := attachmentUUID("volume_uuid", value)
		if message != "" {
			return app.AttachmentCreateRequest{}, message
		}
		request.VolumeID = volumeID
	} else {
		return app.AttachmentCreateRequest{}, invalidActionInput(attachmentKey, raw,
			"'volume_uuid' is a required property")
	}
	allowed := []string{"instance_uuid", "connector", "volume_uuid"}
	if version.AtLeast(3, 54) {
		allowed = append(allowed, "mode")
		if value, present := attachment["mode"]; present {
			mode, valid := jsonString(value)
			if !valid {
				return app.AttachmentCreateRequest{}, invalidActionInput("mode", value,
					pythonRepr(value)+" is not of type 'string'")
			}
			if !slices.Contains(attachModes, mode) {
				return app.AttachmentCreateRequest{}, invalidActionInput("mode", value,
					pythonRepr(value)+" is not one of ['rw', 'ro']")
			}
			request.Mode = mode
		}
	}
	if message := unexpectedActionFields(attachmentKey, raw, attachment, allowed...); message != "" {
		return app.AttachmentCreateRequest{}, message
	}
	return request, unexpectedAttachmentFields(fields)
}

func parseAttachmentUpdate(data []byte) (app.AttachmentConnector, string) {
	fields, message := attachmentEnvelope(data)
	if message != "" {
		return app.AttachmentConnector{}, message
	}
	raw := fields[attachmentKey]
	attachment, _ := jsonObject(raw)
	value, present := attachment["connector"]
	if !present {
		return app.AttachmentConnector{}, invalidActionInput(attachmentKey, raw, "'connector' is a required property")
	}
	connector, isObject := jsonObject(value)
	if !isObject {
		return app.AttachmentConnector{}, invalidActionInput("connector", value,
			pythonRepr(value)+" is not of type 'object'")
	}
	if len(connector) == 0 {
		return app.AttachmentConnector{}, invalidActionInput("connector", value,
			pythonRepr(value)+" should be non-empty")
	}
	if message := unexpectedActionFields(attachmentKey, raw, attachment, "connector"); message != "" {
		return app.AttachmentConnector{}, message
	}
	return parseAttachmentConnector(connector), unexpectedAttachmentFields(fields)
}

func attachmentEnvelope(data []byte) (map[string]json.RawMessage, string) {
	if !json.Valid(data) {
		return nil, malformedRequestBody
	}
	fields, ok := jsonObject(data)
	if !ok {
		return nil, pythonRepr(data) + " is not of type 'object'"
	}
	raw, present := fields[attachmentKey]
	if !present {
		return nil, "'" + attachmentKey + "' is a required property"
	}
	if _, ok := jsonObject(raw); !ok {
		return nil, invalidActionInput(attachmentKey, raw, pythonRepr(raw)+" is not of type 'object'")
	}
	return fields, ""
}

func unexpectedAttachmentFields(fields map[string]json.RawMessage) string {
	extras := make([]string, 0, len(fields))
	for key := range fields {
		if key != attachmentKey && key != "type" {
			extras = append(extras, key)
		}
	}
	if len(extras) == 0 {
		return ""
	}
	return additionalPropertiesMessage(extras)
}

func attachmentUUID(field string, raw json.RawMessage) (string, string) {
	value, valid := jsonString(raw)
	if !valid {
		return "", invalidActionInput(field, raw, pythonRepr(raw)+" is not of type 'string'")
	}
	if !isUUIDLike(value) {
		return "", invalidActionInput(field, raw, pythonRepr(raw)+" is not a 'uuid'")
	}
	return value, ""
}

func parseAttachmentConnector(fields map[string]json.RawMessage) app.AttachmentConnector {
	host, mountPoint, mode := "", "na", app.AttachModeReadWrite
	_, hasHost := fields["host"]
	connector := app.AttachmentConnector{
		Host: &host, HasHost: hasHost, MountPoint: &mountPoint, Mode: &mode, EnforceMultipath: false,
	}
	for key, target := range map[string]**string{
		"host": &connector.Host, "mountpoint": &connector.MountPoint, "mode": &connector.Mode,
	} {
		if raw, present := fields[key]; present {
			*target = connectorText(raw)
		}
	}
	if raw, present := fields["enforce_multipath"]; present {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if decoder.Decode(&value) == nil {
			connector.EnforceMultipath = value
		}
	}
	return connector
}

func connectorText(raw json.RawMessage) *string {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	text := pythonText(raw)
	return &text
}

func describeAttachmentSummaries(attachments []domain.Attachment) []attachmentSummaryBody {
	bodies := make([]attachmentSummaryBody, 0, len(attachments))
	for _, attachment := range attachments {
		bodies = append(bodies, describeAttachmentSummary(attachment))
	}
	return bodies
}

func describeAttachmentSummary(attachment domain.Attachment) attachmentSummaryBody {
	return attachmentSummaryBody{
		ID:       attachment.ID,
		Status:   string(attachment.Status),
		Instance: optionalText(attachment.ServerID),
		VolumeID: attachment.VolumeID,
	}
}

func describeAttachmentDetail(attachment domain.Attachment) attachmentDetailBody {
	attachedAt := ""
	if !attachment.AttachedAt.IsZero() {
		attachedAt = attachment.AttachedAt.UTC().Format(timestampLayout)
	}
	return attachmentDetailBody{
		attachmentSummaryBody: describeAttachmentSummary(attachment),
		AttachedAt:            attachedAt,
		AttachMode:            optionalText(attachment.Mode),
		ConnectionInfo:        attachment.ConnectionInfo,
	}
}
