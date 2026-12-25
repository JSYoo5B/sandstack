// Package baremetal serves the Ironic API.
package baremetal

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// CatalogPath is the endpoint path of the Bare Metal service.
const CatalogPath = "/baremetal"

type handler struct {
	service      *app.Service
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	newRequestID func() string
}

// call is one request of version 1 of the API.
type call struct {
	handler
	http.ResponseWriter
	request *http.Request
	caller  app.Caller
	path    []string
	body    []byte
	// chassis is set for the nodes below a chassis.
	chassis string
}

// Register mounts the API. Pecan dispatches by object rather than by route, so
// one handler takes every path and method below the mount.
func Register(
	router chi.Router,
	service *app.Service,
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) {
	h := handler{
		service: service, tokenContext: tokenContext, endpointURL: endpointURL, newRequestID: newRequestID,
	}
	router.Handle(CatalogPath, h)
	router.Handle(CatalogPath+"/*", h)
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := h.newRequestID()
	w.Header().Set("X-Openstack-Request-Id", id)
	w.Header().Set("Openstack-Request-Id", id)

	body, err := readBody(r)
	if err != nil {
		writeError(w, err)
		return
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, CatalogPath), "/")
	version, err := negotiate(r.Header)
	header := w.Header()
	header.Set("X-OpenStack-Ironic-API-Minimum-Version", minimumVersion)
	header.Set("X-OpenStack-Ironic-API-Maximum-Version", maximumVersion)
	if err != nil {
		writeError(w, err)
		return
	}
	header.Set("X-OpenStack-Ironic-API-Version", "1."+version.text)
	header.Set("Vary", "X-OpenStack-Ironic-API-Version")

	c := call{handler: h, ResponseWriter: w, request: r, body: body, caller: app.Caller{Minor: version.minor}}
	if version.explicit && version.minor < 91 && strings.HasSuffix(path, ".json") {
		path, c.caller.JSONSuffix = strings.TrimSuffix(path, ".json"), true
	}
	if path == "" {
		writeJSON(w, http.StatusOK, h.versions(r))
		return
	}
	c.path = strings.FieldsFunc(path, func(character rune) bool { return character == '/' })
	if c.path[0] == "v1" {
		c.path = c.path[1:]
	}
	if len(c.path) == 0 {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, abort(http.StatusMethodNotAllowed))
			return
		}
		writeJSON(w, http.StatusOK, c.version1())
		return
	}
	token, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	c.caller.Credentials = credentialsOf(token)
	if err := c.route(); err != nil {
		writeError(w, c.inRequestOrder(err))
	}
}

func credentialsOf(token appidentity.TokenContext) policy.Credentials {
	credentials := policy.Credentials{
		UserID: token.UserID, UserDomainID: token.UserDomainID,
		ProjectID: token.ProjectID, ProjectDomainID: token.ProjectDomainID, DomainID: token.DomainID,
		Extra: map[string]any{"project_name": token.ProjectName},
	}
	if token.System {
		credentials.SystemScope = "all"
	}
	for _, role := range token.Roles {
		credentials.Roles = append(credentials.Roles, role.Name)
	}
	return credentials
}

type operation func(call) error

// methods are the operations of one path. Pecan refuses the others with 405.
type methods map[string]operation

func (c call) choose(operations methods) error {
	method := c.request.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	if operate := operations[method]; operate != nil {
		if len(c.path) > 0 && c.path[0] == "" {
			return missingNodeIdent(c)
		}
		return operate(c)
	}
	return abort(http.StatusMethodNotAllowed)
}

// route follows Ironic's tree of controllers.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/__init__.py
func (c call) route() error {
	collection, rest := c.path[0], c.path[1:]
	c.path = rest
	switch collection {
	case "nodes":
		return c.routeNodes()
	case "ports":
		return c.routePorts()
	case "portgroups":
		return c.routePortgroups("")
	case "chassis":
		return c.routeChassis()
	case "shards":
		return c.routeShards()
	case "volume":
		return c.routeVolume("")
	case "deploy_templates":
		return c.routeDeployTemplates()
	case "runbooks":
		return c.routeRunbooks()
	case "inspection_rules":
		return c.routeInspectionRules()
	case "allocations":
		return c.routeAllocations()
	case "drivers":
		return c.routeDrivers()
	case "conductors":
		return c.routeConductors()
	default:
		return abort(http.StatusNotFound)
	}
}

func (c call) url() string { return strings.TrimSuffix(c.endpointURL(c.request, CatalogPath), "/") }

func (c call) links(resource, arguments string) []map[string]any {
	return []map[string]any{
		{"href": c.url() + "/v1/" + resource + "/" + arguments, "rel": "self"},
		{"href": c.url() + "/" + resource + "/" + arguments, "rel": "bookmark"},
	}
}

func (c call) created(resource, uuid string, view map[string]any) error {
	c.Header().Set("Location", c.url()+"/v1/"+resource+"/"+url.PathEscape(uuid))
	return c.reply(http.StatusCreated, view)
}

func (c call) reply(status int, value any) error {
	writeJSON(c.ResponseWriter, status, value)
	return nil
}

// empty answers without a body when the operation succeeded.
func (c call) empty(status int, err error) error {
	if err == nil {
		c.WriteHeader(status)
	}
	return err
}
