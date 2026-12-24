package volume

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// resourceActions names the actions that each Cinder resource registers,
// whatever microversion serves them.
var resourceActions = map[string][]string{
	"volumes": {
		"os-extend", "os-set_bootable", readOnlyAction, "os-retype", "os-volume_upload_image",
		"os-show_image_metadata", setImageMetadataAction, unsetImageMetadataAction,
		initializeConnectionAction, terminateConnectionAction, "os-reserve", "os-unreserve",
		"os-begin_detaching", "os-roll_detaching", attachAction, detachAction, revertAction, reimageAction,
		resetStatusAction, forceDeleteAction, forceDetachAction, migrateAction, migrateCompletionAction,
		extendCompletionAction, unmanageAction,
	},
	"snapshots":       {updateSnapshotStatusAction, unmanageAction, resetStatusAction, forceDeleteAction},
	"backups":         {resetStatusAction, forceDeleteAction},
	"attachments":     {completeAttachmentAction},
	"group_snapshots": {"reset_status"},
	"groups": {
		"reset_status", "delete", "create-from-src", "enable_replication", "disable_replication",
		"failover_replication", "list_replication_targets",
	},
	// The type management extension registers its methods as actions too.
	"types": {"create", "update", "delete", "addProjectAccess", "removeProjectAccess"},
}

// routeActions returns the actions of the resource that the matched action
// route belongs to, or nil for an unknown resource.
func routeActions(r *http.Request) []string {
	pattern := strings.TrimSuffix(chi.RouteContext(r.Context()).RoutePattern(), "/action")
	segments := strings.Split(pattern, "/")
	last := len(segments) - 1
	if last > 0 && strings.HasPrefix(segments[last], "{") {
		last--
	}
	return resourceActions[segments[last]]
}

type missingMethodKey struct{}

// withMissingMethod serves a route whose Cinder controller has no such method.
// Cinder finds that out before it compares the project ID in the path.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L856-L901
func (h handler) withMissingMethod(next projectHandler) http.HandlerFunc {
	serve := h.withProject(next)
	return func(w http.ResponseWriter, r *http.Request) {
		serve(w, r.WithContext(context.WithValue(r.Context(), missingMethodKey{}, next)))
	}
}
