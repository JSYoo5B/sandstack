package identity

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// lastValueBody drops earlier values of repeated keys, which encoding/json
// would otherwise merge into one struct.
func lastValueBody(w http.ResponseWriter, r *http.Request, limit int64) (io.Reader, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return bytes.NewReader(data), nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	data, err = json.Marshal(value)
	return bytes.NewReader(data), err
}
