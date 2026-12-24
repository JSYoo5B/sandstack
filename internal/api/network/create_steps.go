package network

import "net/http"

// createSteps follows the extension controller, which authorizes before it
// checks the quota. A nil createAll stands for a resource of the core plugin,
// which claims native bulk support, without a bulk method.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L453-L567
type createSteps[P, T, B any] struct {
	label        string
	resource     string
	collection   string
	quota        string
	plan         func(data []byte) (P, bool)
	owner        func(P) string
	authorize    func(P) bool
	create       func(P) (T, error)
	createAll    func([]P) ([]T, error)
	fail         func(P, T, error)
	describe     func(P, T) B
	describeBulk func(P, T) B
}

func serveCreate[P, T, B any](h handler, w http.ResponseWriter, r *http.Request, steps createSteps[P, T, B]) {
	data, ok := readCreateBody(w, r, steps.label)
	if !ok {
		return
	}
	bodies, bulk, fault := splitBulkCreate(data, steps.collection, steps.resource)
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return
	}
	if !bulk {
		bodies = [][]byte{data}
	}
	plans := make([]P, len(bodies))
	for i, body := range bodies {
		if plans[i], ok = steps.plan(body); !ok {
			return
		}
	}
	for _, plan := range plans {
		if !steps.authorize(plan) {
			return
		}
	}
	if bulk && steps.quota != "" {
		owners := make([]string, len(plans))
		for i, plan := range plans {
			owners[i] = steps.owner(plan)
		}
		if !h.fitsBulkQuota(w, steps.quota, owners) {
			return
		}
	}
	if !bulk {
		created, err := steps.create(plans[0])
		if err != nil {
			steps.fail(plans[0], created, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]B{steps.resource: steps.describe(plans[0], created)})
		return
	}
	if steps.createAll == nil {
		writeBulkFailure(w)
		return
	}
	created, err := steps.createAll(plans)
	if err != nil {
		var none T
		steps.fail(plans[bulkFailedIndex(err)], none, err)
		return
	}
	describe := steps.describe
	if steps.describeBulk != nil {
		describe = steps.describeBulk
	}
	bodiesOut := make([]B, len(created))
	for i, item := range created {
		bodiesOut[i] = describe(plans[i], item)
	}
	writeJSON(w, http.StatusCreated, map[string][]B{steps.collection: bodiesOut})
}

// failMisnamedBulk answers a collection body named by the resource with an s,
// for a resource whose collection has another name. Neutron prepares the items
// and then fails to find either name.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L723-L742
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L453-L475
func failMisnamedBulk(w http.ResponseWriter, data []byte, resource string, valid func([]byte) bool) bool {
	bodies, bulk, fault := splitBulkCreate(data, resource+"s", resource)
	if fault != nil {
		writeError(w, http.StatusBadRequest, fault.Type, fault.Message)
		return true
	}
	if !bulk {
		return false
	}
	for _, body := range bodies {
		if !valid(body) {
			return true
		}
	}
	writeBulkFailure(w)
	return true
}

func writeBulkFailure(w http.ResponseWriter) {
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
}
