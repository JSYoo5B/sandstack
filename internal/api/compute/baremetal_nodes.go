package compute

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	baremetalRemovedMicroversion = 36
	baremetalRulePrefix          = "os_compute_api:os-baremetal-nodes:"
)

// registerBaremetalNodes serves the Ironic proxy of a cloud without Ironic.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/baremetal_nodes.py
func (h handler) registerBaremetalNodes(router chi.Router, prefix string) {
	nodes := prefix + "/os-baremetal-nodes"
	router.Get(nodes, h.readBaremetalNodes("list"))
	router.Get(nodes+"/{nodeID}", h.readBaremetalNodes("show"))
	router.Post(nodes, h.refuseBaremetalChange("node-create"))
	router.Delete(nodes+"/{nodeID}", h.refuseBaremetalChange("node-delete"))
	router.Post(nodes+"/{nodeID}/action", h.withProject(h.baremetalNodeAction))
}

func (h handler) withBaremetalVersion(
	next func(http.ResponseWriter, *http.Request, requestScope),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if r.Method == http.MethodPost {
			if _, ok := readNovaBody(w, r, "node"); !ok {
				return
			}
		}
		if scope.version.atLeast(baremetalRemovedMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		next(w, r, scope)
	})
}

func (h handler) readBaremetalNodes(action string) http.HandlerFunc {
	return h.withBaremetalVersion(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if refuseUndeclaredQuery(w, r) {
			return
		}
		if h.authorize(w, scope, baremetalRulePrefix+action, policy.Target{}) {
			writeUnexpectedFault(w, "nova.exception.ServiceUnavailable")
		}
	})
}

func writeIronicCommandFault(w http.ResponseWriter, command string) {
	writeFault(w, http.StatusBadRequest, "badRequest",
		"Command not supported. Please use Ironic command "+command+" to perform this action.")
}

func (h handler) refuseBaremetalChange(command string) http.HandlerFunc {
	return h.withBaremetalVersion(func(w http.ResponseWriter, _ *http.Request, _ requestScope) {
		writeIronicCommandFault(w, command)
	})
}

func (h handler) baremetalNodeAction(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "node action")
	if !ok {
		return
	}
	action, _, ok := peekAction(w, data)
	if !ok {
		return
	}
	commands := map[string]string{"add_interface": "port-create", "remove_interface": "port-delete"}
	command, known := commands[action]
	switch {
	case !known:
		writeFault(w, http.StatusBadRequest, "badRequest", "There is no such action: "+action)
	case scope.version.atLeast(baremetalRemovedMicroversion):
		writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
	default:
		writeIronicCommandFault(w, command)
	}
}
