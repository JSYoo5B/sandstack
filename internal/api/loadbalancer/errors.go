package loadbalancer

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
)

// clientError is a request the API layer refuses before the service sees it.
type clientError struct {
	message string
	status  int
}

// errViewOnly refuses to change a path that only answers GET.
var errViewOnly = errors.New("only GET is allowed")

func (e *clientError) Error() string { return e.message }

var statusByKind = map[app.ErrorKind]int{
	app.KindInvalid:     http.StatusBadRequest,
	app.KindForbidden:   http.StatusForbidden,
	app.KindNotFound:    http.StatusNotFound,
	app.KindConflict:    http.StatusConflict,
	app.KindUnsupported: http.StatusNotImplemented,
	app.KindDriver:      http.StatusInternalServerError,
	app.KindInternal:    http.StatusInternalServerError,
}

func writeError(w http.ResponseWriter, err error) {
	var refusal *app.Error
	var client *clientError
	switch {
	case errors.As(err, &refusal):
		writeFault(w, statusByKind[refusal.Kind], refusal.Message)
	case errors.As(err, &client):
		writeFault(w, cmp.Or(client.status, http.StatusBadRequest), client.message)
	default:
		writeFault(w, http.StatusInternalServerError, err.Error())
	}
}

// writeFault writes the error body WSME gives every Octavia controller error.
func writeFault(w http.ResponseWriter, status int, message string) {
	code := "Client"
	if status >= http.StatusInternalServerError {
		code = "Server"
	}
	writeJSON(w, status, body{"faultcode": code, "faultstring": message, "debuginfo": nil})
}

// writeRoutingError writes the body Pecan gives errors outside a controller.
// Octavia's content type hook makes every client prefer JSON.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L678-L705
func writeRoutingError(w http.ResponseWriter, status int, title string, description any) {
	writeJSON(w, status, body{"code": status, "title": title, "description": description})
}

func writeParentNotFound(w http.ResponseWriter, resource, id string) {
	writeRoutingError(w, http.StatusNotFound, "Bad Request", resource+" "+id+" not found.")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
