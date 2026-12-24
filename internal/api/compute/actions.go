package compute

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	actionTimeLayout           = "2006-01-02T15:04:05.000000"
	deletedActionsMicroversion = 21
	actionPagingMicroversion   = 58
	memberEventsMicroversion   = 51
	eventHostMicroversion      = 62
	eventDetailsMicroversion   = 84
)

type requestIDKey struct{}

type actionBody struct {
	Action       string  `json:"action"`
	InstanceUUID string  `json:"instance_uuid"`
	Message      *string `json:"message"`
	ProjectID    string  `json:"project_id"`
	RequestID    string  `json:"request_id"`
	StartTime    string  `json:"start_time"`
	UserID       string  `json:"user_id"`
	UpdatedAt    *string `json:"updated_at,omitempty"`
	Events       any     `json:"events,omitempty"`
}

func assignRequestIDs(newRequestID func() string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := newRequestID()
			w.Header().Set("X-Openstack-Request-Id", requestID)
			w.Header().Set("X-Compute-Request-Id", requestID)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, requestID)))
		})
	}
}

func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey{}).(string)
	return id
}

func (s requestScope) actionRequest() appcompute.ActionRequest {
	return appcompute.ActionRequest{
		ProjectID: s.projectID, UserID: s.userID, RequestID: s.requestID, ActorProjectID: s.actorProjectID,
		UserName: s.userName, ProjectName: s.projectName, Roles: s.credentials.Roles,
		Admin: s.admin, SupportsMultiattach: s.version.atLeast(multiattachVersion),
	}
}

func (h handler) listServerActions(w http.ResponseWriter, r *http.Request, scope requestScope) {
	paged := scope.version.atLeast(actionPagingMicroversion)
	var page appcompute.ActionPage
	if paged {
		var fault string
		if page, fault = parseActionPage(r, scope.version); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	scope, allowed := h.authorizeActionServer(w, r, scope, "os_compute_api:os-instance-actions:list")
	if !allowed {
		return
	}
	listActions := h.service.ListActions
	if scope.version.atLeast(deletedActionsMicroversion) {
		listActions = h.service.ListActionsWithDeleted
	}
	actions, err := listActions(scope.projectID, pathParam(r, "serverID"))
	if err != nil {
		writeActionError(w, r, err)
		return
	}
	if changesOutOfOrder(page.Since, page.Before) {
		writeFault(w, http.StatusBadRequest, "badRequest", changesOrderFault)
		return
	}
	if paged {
		if actions, err = appcompute.PageActions(actions, page); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "Marker None could not be found.")
			return
		}
	}
	response := struct {
		Actions []actionBody   `json:"instanceActions"`
		Links   []resourceLink `json:"links,omitempty"`
	}{Actions: make([]actionBody, len(actions))}
	for i, action := range actions {
		response.Actions[i] = describeAction(action, scope.version)
	}
	if paged && page.Limit > 0 && len(actions) == page.Limit {
		response.Links = h.actionListLinks(r, scope.pathProject, actions[len(actions)-1].RequestID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showServerAction(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeActionServer(w, r, scope, "os_compute_api:os-instance-actions:show")
	if !allowed {
		return
	}
	getAction := h.service.GetAction
	if scope.version.atLeast(deletedActionsMicroversion) {
		getAction = h.service.GetActionWithDeleted
	}
	action, err := getAction(scope.projectID, pathParam(r, "serverID"), pathParam(r, "requestID"))
	if err != nil {
		writeActionError(w, r, err)
		return
	}
	body := describeAction(action, scope.version)
	if events, shown := h.describeActionEvents(action, scope); shown {
		body.Events = events
	}
	writeJSON(w, http.StatusOK, struct {
		Action actionBody `json:"instanceAction"`
	}{Action: body})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L75-L80
func (h handler) authorizeActionServer(
	w http.ResponseWriter, r *http.Request, scope requestScope, action string,
) (requestScope, bool) {
	serverID := pathParam(r, "serverID")
	owner, found := h.service.Owner(serverID)
	if !found && scope.version.atLeast(deletedActionsMicroversion) {
		owner, found = h.service.DeletedOwner(serverID)
	}
	return h.authorizeServerOwner(w, scope, owner, found, action)
}

func describeAction(action domaincompute.Action, version microversion) actionBody {
	body := actionBody{
		Action:       action.Name,
		InstanceUUID: action.ServerID,
		ProjectID:    action.ProjectID,
		RequestID:    action.RequestID,
		StartTime:    action.StartTime.UTC().Format(actionTimeLayout),
		UserID:       action.UserID,
	}
	if action.Message != "" {
		body.Message = &action.Message
	}
	if version.atLeast(actionPagingMicroversion) {
		updatedAt := action.Updated().UTC().Format(actionTimeLayout)
		body.UpdatedAt = &updatedAt
	}
	return body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L57-L73
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L150-L211
func (h handler) describeActionEvents(action domaincompute.Action, scope requestScope) ([]map[string]any, bool) {
	target := policy.Target{"project_id": scope.projectID}
	allowed := func(rule string) bool {
		return h.policy.Authorize(rule, scope.credentials, target) == nil
	}
	privileged := allowed("os_compute_api:os-instance-actions:events")
	if !privileged && !scope.version.atLeast(memberEventsMicroversion) {
		return nil, false
	}
	details := scope.version.atLeast(eventDetailsMicroversion) &&
		allowed("os_compute_api:os-instance-actions:events:details")
	started := action.StartTime.UTC().Format(actionTimeLayout)
	finished := action.Updated().UTC().Format(actionTimeLayout)
	events := make([]map[string]any, 0, len(action.Events))
	for _, step := range slices.Backward(action.Events) {
		event := map[string]any{"event": step.Name, "start_time": started, "finish_time": finished, "result": "Success"}
		if step.Failure != "" {
			event["result"] = "Error"
		}
		if privileged {
			event["traceback"] = nil
		}
		if scope.version.atLeast(eventHostMicroversion) {
			event["hostId"] = hostIDOf(cmp.Or(action.ProjectID, scope.projectID))
			if privileged {
				event["host"] = appcompute.ComputeHost
			}
		}
		if details {
			event["details"] = nil
			if step.Failure != "" {
				event["details"] = step.Failure
			}
		}
		events = append(events, event)
	}
	return events, true
}

var (
	actionPageParameters     = []string{"limit", "marker", "changes-since"}
	actionPageParametersV266 = []string{"limit", "marker", "changes-since", "changes-before"}
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/instance_actions.py#L26-L38
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L96-L115
func parseActionPage(r *http.Request, version microversion) (appcompute.ActionPage, string) {
	query := r.URL.Query()
	parameters := actionPageParameters
	if version.atLeast(changesBeforeMicroversion) {
		parameters = actionPageParametersV266
	}
	if fault := unexpectedQueryFault(r.URL.RawQuery, parameters); fault != "" {
		return appcompute.ActionPage{}, fault
	}
	for _, key := range parameters {
		if values := query[key]; len(values) > 1 {
			return appcompute.ActionPage{}, fmt.Sprintf(
				"Invalid input for query parameters %s. Value: %s. %s is too long", key, pythonList(values), pythonList(values))
		}
	}
	page := appcompute.ActionPage{Limit: maxServerListLimit}
	if query.Has("limit") {
		value := query.Get("limit")
		if value == "" {
			return appcompute.ActionPage{}, "Invalid input for query parameters limit. Value: . '' should be non-empty"
		}
		if strings.Trim(value, "0123456789") != "" {
			return appcompute.ActionPage{}, fmt.Sprintf(
				"Invalid input for query parameters limit. Value: %s. %s does not match '^[0-9]*$'",
				value, pythonRepr(value))
		}
		page.Limit, _ = parseServerListLimit(value)
	}
	if query.Has("marker") {
		marker := query.Get("marker")
		page.Marker = &marker
	}
	if query.Has("changes-since") {
		since, fault := parseServerChangesSince(query.Get("changes-since"))
		if fault != "" {
			return appcompute.ActionPage{}, fault
		}
		page.Since = &since
	}
	if query.Has("changes-before") {
		before, fault := parseServerCheckpoint("changes-before", query.Get("changes-before"))
		if fault != "" {
			return appcompute.ActionPage{}, fault
		}
		page.Before = &before
	}
	return page, ""
}

func orderedQueryKeys(rawQuery string) []string {
	var keys []string
	for part := range strings.SplitSeq(rawQuery, "&") {
		if part == "" {
			continue
		}
		name, _, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(name)
		if err != nil || slices.Contains(keys, key) {
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

func pythonList(values []string) string {
	items := make([]string, len(values))
	for i, value := range values {
		items[i] = pythonRepr(value)
	}
	return "[" + strings.Join(items, ", ") + "]"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/instance_actions.py#L20-L23
func (h handler) actionListLinks(r *http.Request, pathProject, marker string) []resourceLink {
	query := url.Values{}
	for key, values := range r.URL.Query() {
		query.Set(key, values[len(values)-1])
	}
	query.Set("marker", marker)
	href := h.endpointURL(r, Path+computeProjectPath(pathProject)+"/servers/"+pathParam(r, "serverID")+
		"/os-instance-actions") + "?" + query.Encode()
	return []resourceLink{{Rel: "next", Href: href}}
}

func writeActionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrActionNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Action "+pathParam(r, "requestID")+" not found")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server actions.")
	}
}
