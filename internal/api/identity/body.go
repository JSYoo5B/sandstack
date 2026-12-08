package identity

import "net/http"

func (h handler) bodyToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := authToken(r)
	if token == "" && len(r.Header.Values("X-Auth-Token")) == 0 {
		return "", true
	}
	if err := h.service.Validate(token); err != nil {
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return "", false
	}
	return token, true
}

func (h handler) readBody(w http.ResponseWriter, r *http.Request, requestSchema schema) (map[string]any, bool) {
	return h.readSchemaBody(w, r, requestSchema, plain)
}

func (h handler) readBodyPreservingNumbers(w http.ResponseWriter, r *http.Request, requestSchema schema) (map[string]any, bool) {
	return h.readSchemaBody(w, r, requestSchema, plainLegacyValue)
}

func (h handler) readSchemaBody(
	w http.ResponseWriter, r *http.Request, requestSchema schema, convert func(any) any,
) (map[string]any, bool) {
	body, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return nil, false
	}
	if detail, valid := requestSchema.validate(body); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return nil, false
	}
	return convert(body).(map[string]any), true
}
