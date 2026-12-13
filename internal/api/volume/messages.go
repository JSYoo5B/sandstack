package volume

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const (
	messagesPath = projectPath + "/messages"
	messagePath  = messagesPath + "/{messageID}"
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
	router.Get(messagePath, h.withProject(fromVersion(3, 3, h.findMessage)))
	router.Delete(messagePath, h.withProject(fromVersion(3, 3, h.findMessage)))
}

func (h handler) listMessages(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, messageGetAllPolicy) {
		return
	}
	if fault := checkMessageListQuery(orderedQuery(r.URL.RawQuery), volumeVersion(r)); fault != nil {
		writeFault(w, fault.status, fault.kind, fault.message)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]struct{}{"messages": {}})
}

func (h handler) findMessage(w http.ResponseWriter, r *http.Request, _ string) {
	writeMessageNotFound(w, pathParam(r, "messageID"))
}

func writeMessageNotFound(w http.ResponseWriter, id string) {
	writeFault(w, http.StatusNotFound, "itemNotFound", "Message "+id+" could not be found.")
}

func checkMessageListQuery(params []queryParam, version Version) *messageFault {
	if limit, ok := messageQueryParam(params, "limit"); ok {
		canonical, valid := integers.Parse(limit)
		if !valid {
			return badMessageQuery("limit param must be an integer")
		}
		if strings.HasPrefix(canonical, "-") {
			return badMessageQuery("limit param must be positive")
		}
	}
	if !version.AtLeast(3, 5) {
		return nil
	}
	marker, hasMarker := messageQueryParam(params, "marker")
	if offset, ok := messageQueryParam(params, "offset"); ok {
		if _, err := parseVolumeListOffset(offset); err != nil {
			return badMessageQuery(err.Error())
		}
	}
	sortKeys, sortDirs, fault := messageSortParams(params)
	if fault != nil {
		return fault
	}
	filters := generalFilters(params, version)
	if version.AtLeast(3, 31) {
		var err error
		if filters, err = rejectInvalidFilters(filters, "message"); err != nil {
			return badMessageQuery(err.Error())
		}
	}
	for _, dir := range sortDirs {
		if dir != "asc" && dir != "desc" {
			return badMessageQuery("Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.")
		}
	}
	for _, filter := range filters {
		if !slices.Contains(messageColumns, strings.TrimRight(filter.key, "~")) {
			return nil
		}
	}
	if hasMarker {
		return &messageFault{
			status: http.StatusNotFound, kind: "itemNotFound",
			message: "Message " + marker + " could not be found.",
		}
	}
	for _, key := range sortKeys {
		if !slices.Contains(messageColumns, key) {
			return badMessageQuery("Invalid input received: Invalid sort key")
		}
	}
	return nil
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
