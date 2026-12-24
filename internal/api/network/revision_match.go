package network

import (
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

type revisionMatchError struct{ reason string }

func (e revisionMatchError) Error() string {
	return "Bad if-match request: " + e.reason + "."
}

// WebOb's ETag expression uses Python Unicode \s, and requires whitespace
// before every quoted tag except the first. Commas alone are not separators.
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/descriptors.py
var revisionETagPattern = regexp.MustCompile(`(?:^|[\x09-\x0d\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}])(W/)?"((?:\\"|.)*?)"`)

// parseRevisionConstraint implements WebOb's strong ETag selection before
// Neutron's revision constraint parser. Unknown tags and weak tags are ignored.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L46-L61
func parseRevisionConstraint(header string) (*string, error) {
	if header == "" || header == "*" {
		return nil, nil
	}
	matches := revisionETagPattern.FindAllStringSubmatch(header, -1)
	tags := []string{header}
	if len(matches) > 0 {
		tags = nil
		for _, match := range matches {
			if match[1] == "" {
				tags = append(tags, match[2])
			}
		}
	}
	var revision *string
	for _, tag := range tags {
		if !strings.HasPrefix(tag, "revision_number=") {
			continue
		}
		if revision != nil {
			return nil, revisionMatchError{reason: "Multiple revision_number etags are not supported."}
		}
		// Native split has no maxsplit and reads element1, intentionally
		// ignoring a second literal revision_number= within the same tag.
		value := strings.Split(tag, "revision_number=")[1]
		digits := strings.TrimSpace(value)
		digits = strings.TrimPrefix(strings.TrimPrefix(digits, "+"), "-")
		digits = strings.ReplaceAll(digits, "_", "")
		var canonical string
		var valid bool
		if utf8.RuneCountInString(digits) <= 4300 {
			canonical, valid = integers.Parse(value)
		}
		if !valid {
			return nil, revisionMatchError{reason: "Revision number etag must be in the format of revision_number=<int>"}
		}
		revision = &canonical
	}
	return revision, nil
}

// constrainRevision reads a request's If-Match constraint. The returned writer
// answers 412 in place of the handler's response once a write has failed it.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py#L180-L250
func constrainRevision(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *app.RevisionMatch, bool) {
	expected, err := parseRevisionConstraint(strings.Join(r.Header.Values("If-Match"), ", "))
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return w, nil, false
	}
	if expected == nil {
		return w, nil, true
	}
	match := app.NewRevisionMatch(*expected)
	return &revisionWriter{ResponseWriter: w, match: match}, match, true
}

// refuseRevisionMatch reads the constraint of a write to a resource that
// Neutron cannot match by revision.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py#L222-L250
func refuseRevisionMatch(
	w http.ResponseWriter, r *http.Request, collection string,
) (http.ResponseWriter, *app.RevisionMatch, bool) {
	w, match, ok := constrainRevision(w, r)
	if constrained, isConstrained := w.(*revisionWriter); isConstrained {
		constrained.collection = collection
	}
	return w, match, ok
}

// checkRevisionHeader applies what Neutron does with If-Match before a
// resource handler runs. Updates and deletes parse it in their handlers, after
// the body. A revision fails inside Neutron where its controller cannot take a
// constraint: on a request without a resource ID, and on quotas, tags, and
// agent scheduler bindings.
// Extension resources are served by Neutron's legacy controllers, networks,
// subnets, and ports by its Pecan hook.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L93-L101
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L91-L123
func checkRevisionHeader(w http.ResponseWriter, r *http.Request) bool {
	pattern := chi.RouteContext(r.Context()).RoutePattern()
	if pattern == Path+"/" || strings.HasPrefix(pattern, Path+"/extensions") {
		return true
	}
	uncontrolled := strings.HasPrefix(pattern, Path+"/quotas/") || strings.Contains(pattern, "/tags") ||
		strings.Contains(pattern, "/dhcp-") || strings.Contains(pattern, "/l3-")
	if !uncontrolled && !strings.HasPrefix(pattern, Path+"/auto-allocated-topology/") &&
		(r.Method == http.MethodPut || r.Method == http.MethodDelete) {
		return true
	}
	expected, err := parseRevisionConstraint(strings.Join(r.Header.Values("If-Match"), ", "))
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return false
	}
	nested := strings.HasSuffix(pattern, "_rules") || strings.HasSuffix(pattern, "/port_forwardings") ||
		strings.HasSuffix(pattern, "/bindings")
	if expected != nil && (uncontrolled || nested || !strings.Contains(pattern, "{")) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
		return false
	}
	return true
}

type revisionWriter struct {
	http.ResponseWriter
	match      *app.RevisionMatch
	collection string
	replaced   bool
}

func (w *revisionWriter) WriteHeader(status int) {
	failure := w.match.Failure()
	if w.match.Refused() {
		w.replaced = true
		writeError(w.ResponseWriter, http.StatusBadRequest, "BadRequest",
			"Bad "+w.collection+" request: Revision matching not supported for this resource.")
		return
	}
	if failure == nil {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.replaced = true
	writeError(w.ResponseWriter, http.StatusPreconditionFailed, "RevisionNumberConstraintFailed", failure.Error())
}

func (w *revisionWriter) Write(data []byte) (int, error) {
	if w.replaced {
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}
