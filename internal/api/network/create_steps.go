package network

import "net/http"

type createSteps[P, T, B any] struct {
	label      string
	resource   string
	collection string
	quota      string
	plan       func(data []byte) (P, bool)
	owner      func(P) string
	authorize  func(P) bool
	create     func(P) (T, error)
	createAll  func([]P) ([]T, error)
	fail       func(P, T, error)
	describe   func(P, T) B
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
	if bulk && steps.quota != "" {
		owners := make([]string, len(plans))
		for i, plan := range plans {
			owners[i] = steps.owner(plan)
		}
		if !h.fitsBulkQuota(w, steps.quota, owners) {
			return
		}
	}
	for _, plan := range plans {
		if !bulk && steps.quota != "" && !h.service.WithinQuota(steps.quota, steps.owner(plan), 1) {
			continue
		}
		if !steps.authorize(plan) {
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
	created, err := steps.createAll(plans)
	if err != nil {
		var none T
		steps.fail(plans[bulkFailedIndex(err)], none, err)
		return
	}
	bodiesOut := make([]B, len(created))
	for i, item := range created {
		bodiesOut[i] = steps.describe(plans[i], item)
	}
	writeJSON(w, http.StatusCreated, map[string][]B{steps.collection: bodiesOut})
}

func rejectUnsupportedBulk(w http.ResponseWriter, data []byte, collection, resource string) bool {
	envelope, err := readUniqueObject(data)
	if err != nil {
		return false
	}
	if _, bulk := envelope[collection]; !bulk {
		return false
	}
	if _, single := envelope[resource]; single {
		return false
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Unable to find '"+resource+"' in request body")
	return true
}
