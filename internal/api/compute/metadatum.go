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
	body, ok := readNovaBody(w, r, "server metadata item")
	if !ok || !validateNovaBody(w, body, imageMetadatumSchema) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:server-metadata:update")
	if !allowed {
		return
	}
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_metadata.py#L84-L92
	values := stringFields(body.fields["meta"])
	key := metadataPathKey(r)
	value, found := values[key]
	if !found {
		if _, err := h.service.GetMetadata(scope.projectID, pathParam(r, "serverID")); err != nil {
			writeMetadataResult(w, r, http.StatusOK, nil, err)
			return
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
		return
	}
	err := h.service.PutMetadatum(scope.actionRequest(), pathParam(r, "serverID"), key, value)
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
