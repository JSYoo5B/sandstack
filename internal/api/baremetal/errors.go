package baremetal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf16"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
)

// fault is an error of the API layer. Pecan writes its own errors in another
// form than Ironic's controllers do.
type fault struct {
	status int
	detail string
	pecan  bool
	// bare marks a refusal of the middleware that reads the body. It stands
	// outside the one that wraps the other errors.
	//
	// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/app.py
	bare bool
}

func (f fault) Error() string { return f.detail }

// abort is an error that Pecan raises before a controller runs.
func abort(status int, detail ...string) error {
	return fault{status: status, detail: strings.Join(detail, ""), pecan: true}
}

func invalid(format string, args ...any) error {
	return fault{status: http.StatusBadRequest, detail: fmt.Sprintf(format, args...)}
}

func notAcceptable() error {
	return fault{status: http.StatusNotAcceptable, detail: "Request not acceptable."}
}

func notFound(detail string) error { return fault{status: http.StatusNotFound, detail: detail} }

var kindStatus = map[app.Kind]int{
	app.KindInvalid: http.StatusBadRequest, app.KindForbidden: http.StatusForbidden,
	app.KindNotFound: http.StatusNotFound, app.KindNotAcceptable: http.StatusNotAcceptable,
	app.KindConflict: http.StatusConflict, app.KindInternal: http.StatusInternalServerError,
}

// webobTitles are the reasons that differ from net/http.
var webobTitles = map[int]string{http.StatusRequestEntityTooLarge: "Request Entity Too Large"}

// writeError puts an error into the string member that Ironic's middleware
// wraps around every refusal.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/middleware/parsable_error.py
func writeError(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, err.Error()
	var refusal *app.Error
	var raised fault
	switch {
	case errors.As(err, &raised):
		status = raised.status
	case errors.As(err, &refusal):
		status = kindStatus[refusal.Kind]
	}
	if raised.bare {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"faultcode": "Client", "faultstring": %s}`, quote(message))
		return
	}
	var content string
	if raised.pecan {
		title := webobTitles[status]
		if title == "" {
			title = http.StatusText(status)
		}
		content = fmt.Sprintf(`{"code": %d, "title": %s, "description": %s}`, status, quote(title), quote(message))
	} else {
		code := "Client"
		if status >= http.StatusInternalServerError {
			code = "Server"
		}
		content = fmt.Sprintf(`{"faultcode": %s, "faultstring": %s, "debuginfo": null}`, quote(code), quote(message))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error_message": %s}`, quote(content))
}

// quote is json.dumps of a string.
func quote(value string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	var quoted strings.Builder
	for _, character := range strings.TrimSuffix(buffer.String(), "\n") {
		switch {
		case character < 0x80:
			quoted.WriteRune(character)
		case character > 0xffff:
			high, low := utf16.EncodeRune(character)
			fmt.Fprintf(&quoted, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&quoted, `\u%04x`, character)
		}
	}
	return quoted.String()
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
