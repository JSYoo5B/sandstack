package loadbalancer

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// clientError is a request the API layer refuses before the service sees it.
type clientError struct {
	message string
}

func (e *clientError) Error() string { return e.message }

var statusByKind = map[app.ErrorKind]int{
	app.KindInvalid:     http.StatusBadRequest,
	app.KindForbidden:   http.StatusForbidden,
	app.KindNotFound:    http.StatusNotFound,
	app.KindConflict:    http.StatusConflict,
	app.KindUnsupported: http.StatusNotImplemented,
	app.KindDriver:      http.StatusInternalServerError,
}

func writeError(w http.ResponseWriter, err error) {
	var refusal *app.Error
	var client *clientError
	switch {
	case errors.As(err, &refusal):
		writeFault(w, statusByKind[refusal.Kind], refusal.Message)
	case errors.As(err, &client):
		writeFault(w, http.StatusBadRequest, client.message)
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

// writeRoutingError answers an error outside a controller. Pecan writes its
// own JSON when the client prefers that and otherwise leaves it to WebOb.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py
func writeRoutingError(
	w http.ResponseWriter, r *http.Request, status int, title, explanation, detail string,
) {
	accept := strings.Join(r.Header.Values("Accept"), ",")
	if webob.Accepts(accept, "text/plain") || webob.Accepts(accept, "text/html") {
		webob.Write(w, r, status, explanation, detail)
		return
	}
	writeJSON(w, status, body{"code": status, "title": title, "description": detail})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
