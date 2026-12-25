package volume

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	messagesPath = projectPath + "/messages"
	messagePath  = messagesPath + "/{messageID}"

	messageTimeLayout = "2006-01-02T15:04:05.000000"
)

var messageColumns = []string{
	"created_at", "updated_at", "deleted_at", "deleted", "id", "project_id", "message_level",
	"request_id", "resource_type", "resource_uuid", "event_id", "detail_id", "action_id", "expires_at",
}

type messageFault struct {
	status  int
	kind    string
	message string
}

func (h handler) registerMessageRoutes(router chi.Router) {
	router.Get(messagesPath, h.withProject(fromVersion(3, 3, h.listMessages)))
	router.Get(messagePath, h.withProject(fromVersion(3, 3, h.showMessage)))
	router.Delete(messagePath, h.withProject(fromVersion(3, 3, h.deleteMessage)))
}

type messageBody struct {
	ID              string       `json:"id"`
	EventID         string       `json:"event_id"`
	UserMessage     string       `json:"user_message"`
	MessageLevel    string       `json:"message_level"`
	CreatedAt       string       `json:"created_at"`
	GuaranteedUntil string       `json:"guaranteed_until"`
	RequestID       *string      `json:"request_id"`
	Links           []volumeLink `json:"links"`
	ResourceType    string       `json:"resource_type"`
	ResourceUUID    string       `json:"resource_uuid"`
}

func (h handler) describeMessage(r *http.Request, message app.MessageView) messageBody {
	resourcePath := projectLinkPath(r) + "/messages/" + message.ID
	body := messageBody{
		ID:              message.ID,
		EventID:         message.EventID,
		UserMessage:     message.UserMessage,
		MessageLevel:    message.Level,
		CreatedAt:       message.CreatedAt.Format(messageTimeLayout),
		GuaranteedUntil: message.ExpiresAt.Format(messageTimeLayout),
		Links: []volumeLink{
			{Href: h.endpointURL(r, Path+resourcePath), Rel: "self"},
			{Href: h.endpointURL(r, serviceRoot+resourcePath), Rel: "bookmark"},
		},
		ResourceType: message.ResourceType,
		ResourceUUID: message.ResourceUUID,
	}
	if message.RequestID != "" {
		body.RequestID = &message.RequestID
	}
	return body
}

func (h handler) listMessages(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, messageGetAllPolicy) {
		return
	}
	viewer := app.MessageQuery{ProjectID: projectID, Admin: h.allowed(r, projectID, "context_is_admin")}
	if refuseUndecodableQuery(w, r) {
		return
	}
	query, empty, fault := h.messageListQuery(viewer, orderedQuery(r.URL.RawQuery), volumeVersion(r))
	if fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	var messages []app.MessageView
	if !empty {
		var err error
		if messages, err = h.service.Messages(query); err != nil {
			writeMessageNotFound(w, query.Marker)
			return
		}
	}
	bodies := []messageBody{}
	for _, message := range messages {
		bodies = append(bodies, h.describeMessage(r, message))
	}
	response := struct {
		Messages []messageBody `json:"messages"`
		Links    []volumeLink  `json:"messages_links,omitempty"`
	}{Messages: bodies}
	values := webob.Query(r.URL.RawQuery)
	limit := maxDetailPageLimit
	if requested, ok := messageQueryParam(orderedQuery(r.URL.RawQuery), "limit"); ok {
		parsed, err := parseLimitParam(requested)
		if err == nil {
			limit = min(parsed, maxDetailPageLimit)
		}
	}
	if len(bodies) > 0 && len(bodies) == limit {
		response.Links = h.detailListLinks(r, values, Path+projectLinkPath(r)+"/messages", bodies[len(bodies)-1].ID)
	}
	writeJSON(w, http.StatusOK, response)
}

// visibleMessage loads a message that the token may see and checks the rule
// against the message's project.
func (h handler) visibleMessage(
	w http.ResponseWriter, r *http.Request, projectID, rule string,
) (app.MessageView, bool) {
	id := pathParam(r, "messageID")
	message, err := h.service.Message(id)
	if err != nil || message.ProjectID != projectID && !h.allowed(r, projectID, "context_is_admin") {
		writeMessageNotFound(w, id)
		return app.MessageView{}, false
	}
	return message, h.authorize(w, r, message.ProjectID, rule)
}

func (h handler) showMessage(w http.ResponseWriter, r *http.Request, projectID string) {
	message, ok := h.visibleMessage(w, r, projectID, messageGetPolicy)
	if ok {
		writeJSON(w, http.StatusOK, map[string]messageBody{"message": h.describeMessage(r, message)})
	}
}

func (h handler) deleteMessage(w http.ResponseWriter, r *http.Request, projectID string) {
	message, ok := h.visibleMessage(w, r, projectID, messageDeletePolicy)
	if !ok {
		return
	}
	if err := h.service.DeleteMessage(message.ID); err != nil {
		writeMessageNotFound(w, message.ID)
		return
	}
	writeEmptyBody(w, http.StatusNoContent)
}

func writeMessageNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Message "+id+" could not be found.")
}

// messageListQuery checks a list query in Cinder's order. It reports an empty
// list for a filter that names no message column.
func (h handler) messageListQuery(
	query app.MessageQuery, params []queryParam, version Version,
) (app.MessageQuery, bool, *messageFault) {
	query.Limit = maxDetailPageLimit
	if limit, ok := messageQueryParam(params, "limit"); ok {
		parsed, err := parseLimitParam(limit)
		if err != nil {
			return query, false, badMessageQuery(err.Error())
		}
		if version.AtLeast(3, 5) {
			query.Limit = min(parsed, maxDetailPageLimit)
		}
	}
	if !version.AtLeast(3, 5) {
		return query, false, nil
	}
	marker, hasMarker := messageQueryParam(params, "marker")
	if offset, ok := messageQueryParam(params, "offset"); ok {
		parsed, err := parseVolumeListOffset(offset)
		if err != nil {
			return query, false, badMessageQuery(err.Error())
		}
		query.Offset = parsed
	}
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return query, false, fault
	}
	filters := generalFilters(params)
	if version.AtLeast(3, 31) {
		var err error
		if filters, err = checkFilterKeys(filters, "message", query.Admin); err != nil {
			return query, false, badMessageQuery(err.Error())
		}
	}
	for _, dir := range sortDirs {
		if dir != "asc" && dir != "desc" {
			return query, false,
				badMessageQuery("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")
		}
	}
	for _, filter := range filters {
		if !slices.Contains(messageColumns, strings.TrimRight(filter.key, "~")) {
			return query, true, nil
		}
		query.Filters = append(query.Filters, app.MessageFilter{Key: filter.key, Value: filter.value})
	}
	if hasMarker {
		if message, err := h.service.Message(marker); err != nil || !query.Admin && message.ProjectID != query.ProjectID {
			return query, false, &messageFault{
				status: http.StatusNotFound, kind: "itemNotFound",
				message: "Message " + marker + " could not be found.",
			}
		}
		query.Marker = marker
	}
	for index, key := range sortKeys {
		if !slices.Contains(messageColumns, key) {
			return query, false, badMessageQuery("Invalid input received: Invalid sort key")
		}
		descending := sortDirs[min(index, len(sortDirs)-1)] == "desc"
		query.Sort = append(query.Sort, app.MessageSort{Key: key, Descending: descending})
	}
	return query, false, nil
}

func messageSortParams(params []queryParam) ([]string, []string, *messageFault) {
	sort, hasSort := messageQueryParam(params, "sort")
	sortKey, hasSortKey := messageQueryParam(params, "sort_key")
	sortDir, hasSortDir := messageQueryParam(params, "sort_dir")
	if hasSort && (hasSortKey || hasSortDir) {
		return nil, nil, badMessageQuery("The 'sort_key' and 'sort_dir' parameters are deprecated " +
			"and cannot be used with the 'sort' parameter.")
	}
	if !hasSort {
		if !hasSortKey {
			sortKey = "created_at"
		}
		if !hasSortDir {
			sortDir = "desc"
		}
		return []string{strings.TrimSpace(sortKey)}, []string{strings.TrimSpace(sortDir)}, nil
	}
	var keys, dirs []string
	for _, entry := range strings.Split(strings.TrimSpace(sort), ",") {
		key, dir, _ := strings.Cut(entry, ":")
		if dir == "" {
			dir = "desc"
		}
		keys = append(keys, strings.TrimSpace(key))
		dirs = append(dirs, strings.TrimSpace(dir))
	}
	return keys, dirs, nil
}

func messageQueryParam(params []queryParam, key string) (string, bool) {
	index := slices.IndexFunc(params, func(param queryParam) bool { return param.key == key })
	if index < 0 {
		return "", false
	}
	return params[index].value, true
}

func badMessageQuery(message string) *messageFault {
	return &messageFault{status: http.StatusBadRequest, kind: "badRequest", message: message}
}
