package keymanager

import (
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	versionHeader   = "OpenStack-API-Version"
	serviceType     = "key-manager"
	maxMicroversion = 3

	// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py#L724-L741
	malformedExplanation = "The server could not comply with the request since\r\n" +
		"it is either malformed or otherwise incorrect.\r\n"
)

const jsonHome = "application/json-home"

var versionTypes = []string{"application/json", jsonHome}

// negotiateVersion returns the minor version that the request selects, 1.0
// without one. It answers the request itself when the version is not served,
// and such an answer names no version.
// https://github.com/openstack/microversion-parse/blob/e2229deb70ea52746ab9faf70ffd1f71417d7368/microversion_parse/middleware.py#L77-L124
func negotiateVersion(w http.ResponseWriter, r *http.Request) (int, bool) {
	requested := requestedVersion(r)
	major, minor, problem := parseVersion(requested)
	if problem != "" {
		webob.Write(w, r, http.StatusBadRequest, malformedExplanation,
			"Invalid microversion: invalid version string: "+requested+"; "+problem)
		return 0, false
	}
	if major != 1 || minor < 0 || minor > maxMicroversion {
		writeNotAcceptable(w, r, "Invalid microversion: Unacceptable version header: "+requested)
		return 0, false
	}
	w.Header().Set(versionHeader, fmt.Sprintf("%s 1.%d", serviceType, minor))
	w.Header().Add("Vary", strings.ToLower(versionHeader))
	return minor, true
}

// requestedVersion reads the last header entry for this service.
func requestedVersion(r *http.Request) string {
	entries := strings.Split(strings.Join(r.Header.Values(versionHeader), ","), ",")
	for _, entry := range slices.Backward(entries) {
		entry = pythontext.TrimSpace(entry)
		end := strings.IndexFunc(entry, pythontext.IsSpace)
		if end < 0 || !strings.EqualFold(entry[:end], serviceType) {
			continue
		}
		version := pythontext.TrimSpace(entry[end:])
		if version == "latest" {
			return fmt.Sprintf("1.%d", maxMicroversion)
		}
		return version
	}
	return "1.0"
}

var integerPattern = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

// parseVersion reports Python's own message for a malformed version.
func parseVersion(version string) (major, minor int, problem string) {
	parts := strings.SplitN(version, ".", 2)
	numbers := make([]int, len(parts))
	for i, part := range parts {
		digits := pythontext.TrimSpace(part)
		if !integerPattern.MatchString(digits) {
			return 0, 0, "invalid literal for int() with base 10: " + pythontext.Repr(part)
		}
		number, err := strconv.Atoi(strings.ReplaceAll(digits, "_", ""))
		if err != nil {
			number = math.MaxInt
		}
		numbers[i] = number
	}
	if len(numbers) == 1 {
		return 0, 0, "Version.__new__() missing 1 required positional argument: 'minor'"
	}
	return numbers[0], numbers[1], ""
}

// writeNotAcceptable prints the Accept header as WebOb's template does, which
// keeps the placeholder when the request has none.
// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py#L827-L846
func writeNotAcceptable(w http.ResponseWriter, r *http.Request, detail string) {
	accept := "${HTTP_ACCEPT}"
	if len(r.Header.Values("Accept")) > 0 {
		accept = acceptHeader(r)
	}
	const before = "The resource could not be generated that was acceptable to your browser\n(content of type "
	const after = ". <br /><br />\n"
	webob.WriteBody(w, r, http.StatusNotAcceptable, before+accept+after+detail,
		before+webob.EscapeHTML(accept)+after+webob.EscapeHTML(detail))
}

type versionLink struct {
	Rel  string `json:"rel"`
	Type string `json:"type,omitempty"`
	Href string `json:"href"`
}

type mediaType struct {
	Base string `json:"base"`
	Type string `json:"type"`
}

type versionView struct {
	ID         string        `json:"id"`
	Status     string        `json:"status"`
	MinVersion string        `json:"min_version,omitempty"`
	MaxVersion string        `json:"max_version,omitempty"`
	Links      []versionLink `json:"links"`
	MediaTypes []mediaType   `json:"media-types,omitempty"`
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/versions.py#L90-L122
func (h *handler) versionInfo(r *http.Request, minor int) versionView {
	view := versionView{ID: "v1", Links: []versionLink{
		{Rel: "self", Href: h.endpointURL(r, v1Path+"/")},
		{Rel: "describedby", Type: "text/html", Href: "https://docs.openstack.org/"},
	}}
	if minor == 0 {
		view.Status = "stable"
		view.MediaTypes = []mediaType{{
			Base: "application/json", Type: "application/vnd.openstack.key-manager-v1+json",
		}}
		return view
	}
	view.Status, view.MinVersion, view.MaxVersion = "CURRENT", "1.0", fmt.Sprintf("1.%d", maxMicroversion)
	return view
}

// The version root has no JSON error hook, so Pecan writes JSON only for a
// client that accepts neither text form.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L683-L704
func refuseRootMedia(w http.ResponseWriter, r *http.Request) {
	if acceptsOnlyJSON(r) {
		writeFault(w, &fault{status: http.StatusNotAcceptable, kind: bare}, "")
		return
	}
	writeNotAcceptable(w, r, "")
}

func acceptsOnlyJSON(r *http.Request) bool {
	accept := acceptHeader(r)
	return webob.Accepts(accept, "application/json") && !webob.Accepts(accept, "text/plain") &&
		!webob.Accepts(accept, "text/html")
}

// redirectToVersion sends a client that prefers the JSON home format to the
// v1 root, which answers with its version document.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/versions.py#L209-L226
// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py#L538-L543
func (h *handler) redirectToVersion(w http.ResponseWriter, r *http.Request) {
	location := h.endpointURL(r, v1Path+"/")
	w.Header().Set("Location", location)
	if acceptsOnlyJSON(r) {
		writeFault(w, &fault{status: http.StatusFound, kind: bare}, "")
		return
	}
	const format = "The resource was found at <a href=\"%[1]s\">%[1]s</a>;\nyou should be redirected automatically.\n\n"
	webob.WriteBody(w, r, http.StatusFound, fmt.Sprintf(format, location),
		fmt.Sprintf(format, webob.EscapeHTML(location)))
}

func (h *handler) registerVersions(router chi.Router) {
	root := func(w http.ResponseWriter, r *http.Request) {
		minor, ok := negotiateVersion(w, r)
		if !ok {
			return
		}
		offers := versionTypes
		if r.Method != http.MethodGet {
			offers = []string{"text/html"}
		}
		if !acceptable(r, offers) {
			refuseRootMedia(w, r)
			return
		}
		if r.Method != http.MethodGet {
			const refusal = " is not allowed for this resource. <br /><br />\n"
			w.Header().Set("Allow", http.MethodGet)
			webob.WriteBody(w, r, http.StatusMethodNotAllowed, "The method "+r.Method+refusal,
				"The method "+webob.EscapeHTML(r.Method)+refusal)
			return
		}
		if webob.BestMatch(acceptHeader(r), versionTypes...) == jsonHome {
			h.redirectToVersion(w, r)
			return
		}
		info := h.versionInfo(r, minor)
		if minor == 0 {
			writeJSON(w, http.StatusMultipleChoices,
				map[string]any{"versions": map[string]any{"values": []versionView{info}}})
			return
		}
		writeJSON(w, http.StatusMultipleChoices, map[string]any{"versions": []versionView{info}})
	}
	router.HandleFunc(Path, root)
	router.HandleFunc(Path+"/", root)
}

var showVersion = action{operation: "Version retrieval", offers: versionTypes, serve: func(c *call) error {
	return c.json(http.StatusOK, map[string]any{"version": c.versionInfo(c.r, c.version)})
}}
