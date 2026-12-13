package compute

import (
	"context"
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	actionTimeLayout           = "2006-01-02T15:04:05.000000"
	deletedActionsMicroversion = 21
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
		Admin: s.admin,
	}
}

func (h handler) listServerActions(w http.ResponseWriter, r *http.Request, scope requestScope) {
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
	response := struct {
		Actions []actionBody `json:"instanceActions"`
	}{Actions: make([]actionBody, len(actions))}
	for i, action := range actions {
		response.Actions[i] = describeAction(action)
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
	writeJSON(w, http.StatusOK, struct {
		Action actionBody `json:"instanceAction"`
	}{Action: describeAction(action)})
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

func describeAction(action domaincompute.Action) actionBody {
	return actionBody{
		Action:       action.Name,
		InstanceUUID: action.ServerID,
		ProjectID:    action.ProjectID,
		RequestID:    action.RequestID,
		StartTime:    action.StartTime.UTC().Format(actionTimeLayout),
		UserID:       action.UserID,
	}
}

func writeActionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrActionNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Action for request_id "+pathParam(r, "requestID")+
			" on instance "+pathParam(r, "serverID")+" not found")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server actions.")
	}
}
