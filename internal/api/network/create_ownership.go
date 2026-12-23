package network

import (
	"encoding/json"
	"net/http"
	"reflect"
)

// rejectForeignProject runs the owner checks that upstream applies to a create
// body before it looks at any attribute. A body without a resource object is
// left to the resource parser.
func (c policyCaller) rejectForeignProject(
	w http.ResponseWriter, data []byte, resource, projectID string,
) bool {
	var body map[string]json.RawMessage
	var attributes map[string]any
	if json.Unmarshal(data, &body) != nil || json.Unmarshal(body[resource], &attributes) != nil {
		return false
	}
	owner, hasProject := attributes["project_id"]
	tenant, hasTenant := attributes["tenant_id"]
	if !hasProject {
		owner = tenant
	}
	switch {
	case hasProject && hasTenant && !reflect.DeepEqual(owner, tenant):
		writeResourceRequestError(w, badResourceRequest("'project_id' and 'tenant_id' do not match"))
	case (hasProject || hasTenant) && owner != projectID && !c.global && !c.unscoped && !c.admin():
		writeResourceRequestError(w, badResourceRequest("Specifying 'project_id' other than the "+
			"authenticated project in request is not allowed for the current user."))
	default:
		return false
	}
	return true
}
