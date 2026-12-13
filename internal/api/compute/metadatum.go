package compute

import "net/http"

type metadatumResponse struct {
	Meta map[string]string `json:"meta"`
}

func (h handler) showServerMetadatum(w http.ResponseWriter, r *http.Request, scope requestScope) {
	key := metadataPathKey(r)
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:server-metadata:show")
	if !allowed {
		return
	}
	value, err := h.service.GetMetadatum(scope.projectID, pathParam(r, "serverID"), key)
	writeMetadataResult(w, r, http.StatusOK, metadatumResponse{Meta: map[string]string{key: value}}, err)
}

func (h handler) writeServerMetadatum(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server metadata item")
	if !ok {
		return
	}
	values, err := parseMetadata(data, "meta")
	if err != nil || len(values) != 1 {
		writeFault(w, http.StatusBadRequest, "badRequest", "Expected a meta object with one metadata key and value.")
		return
	}
	key := metadataPathKey(r)
	value, found := values[key]
	if !found {
		writeFault(w, http.StatusBadRequest, "badRequest", "The metadata key must match the URL.")
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:server-metadata:update")
	if !allowed {
		return
	}
	err = h.service.PutMetadatum(scope.actionRequest(), pathParam(r, "serverID"), key, value)
	writeMetadataResult(w, r, http.StatusOK, metadatumResponse{Meta: values}, err)
}

func (h handler) deleteServerMetadatum(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:server-metadata:delete")
	if !allowed {
		return
	}
	err := h.service.DeleteMetadatum(
		scope.actionRequest(), pathParam(r, "serverID"), metadataPathKey(r),
	)
	writeMetadataResult(w, r, http.StatusNoContent, nil, err)
}

func metadataPathKey(r *http.Request) string {
	return pathParam(r, "metadataKey")
}
