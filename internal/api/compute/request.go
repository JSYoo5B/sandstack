package compute

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const maxRequestBody = 112 * 1024

var errInvalidObject = errors.New("expected a JSON object without repeated fields")

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L105-L125
func readRequestBody(w http.ResponseWriter, r *http.Request, operation string) ([]byte, bool) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		switch {
		case err == nil && (mediaType == "text/plain" || mediaType == jsonMediaType ||
			mediaType == "application/vnd.openstack.compute+json"):
		default:
			writeFault(w, http.StatusUnsupportedMediaType, "badMediaType", "Unsupported Content-Type")
			return nil, false
		}
	}
	return readLimitedBody(w, r, operation)
}

// The size limit filter raises its own exception from the read, outside Nova's
// faults.
// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/sizelimit.py#L67-L78
func readLimitedBody(w http.ResponseWriter, r *http.Request, operation string) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			webob.Write(w, r, http.StatusRequestEntityTooLarge, "Request is too large. Larger than 114688.", "")
			return nil, false
		}
		writeFault(w, http.StatusBadRequest, "badRequest", "Unable to read the "+operation+" request.")
		return nil, false
	}
	return data, true
}

func readUniqueObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errInvalidObject
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil, errInvalidObject
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, errInvalidObject
		}
		fields[key] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return nil, errInvalidObject
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errInvalidObject
	}
	return fields, nil
}
