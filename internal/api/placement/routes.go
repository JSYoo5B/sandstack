// Package placement serves the Placement API.
package placement

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// Path is the mount point of the service.
const Path = "/placement"

const (
	jsonMedia       = "application/json"
	requestIDHeader = "X-Openstack-Request-Id"
)

type handler struct {
	service      *app.Service
	policy       *app.Policy
	now          func() time.Time
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	newRequestID func() string
}

// operation serves one method of a route. Before it runs, the checks that
// Placement's decorators make have passed.
type operation struct {
	serve func(*call) error
	// action is the policy that the caller needs, if serve does not check it.
	action string
	// since is the first microversion with the operation. An older one gets a
	// 404 response, or a 405 response when hidden is set.
	since  version
	hidden bool
	// media names the header to check: Accept, or Content-Type of a body.
	media mediaCheck
	// mediaFirst checks the media type before the microversion.
	mediaFirst bool
	// bodyBefore ends the microversions that have a body.
	bodyBefore version
}

type mediaCheck int

const (
	anyMedia mediaCheck = iota
	acceptsJSON
	sendsJSON
)

type route struct {
	path    string
	methods []methodOperation
}

type methodOperation struct {
	method string
	operation
}

// Register installs the routes of Placement in the order of its declarations,
// which is also the order of the Allow header.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handler.py#L52-L133
func Register(
	router chi.Router, service *app.Service, enforcer *app.Policy, now func() time.Time,
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string, newRequestID func() string,
) {
	h := handler{
		service: service, policy: enforcer, now: now,
		tokenContext: tokenContext, endpointURL: endpointURL, newRequestID: newRequestID,
	}
	for _, r := range routes() {
		router.Handle(Path+r.path, h.dispatch(r.methods))
	}
}

// Unrouted answers a path that Placement does not have.
func Unrouted(newRequestID func() string) http.Handler {
	h := handler{newRequestID: newRequestID}
	return h.dispatch(nil)
}

func routes() []route {
	const (
		get, put, post, remove = http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete

		providers = "/resource_providers"
		provider  = providers + "/{uuid}"
	)
	root := []methodOperation{{get, operation{serve: showVersions}}}
	return []route{
		{"", root},
		{"/", root},
		{"/resource_classes", []methodOperation{
			{get, operation{serve: listResourceClasses, action: "resource_classes:list", since: 2, media: acceptsJSON}},
			{post, operation{serve: createResourceClass, action: "resource_classes:create", since: 2, media: sendsJSON}},
		}},
		{"/resource_classes/{name}", []methodOperation{
			{get, operation{serve: showResourceClass, action: "resource_classes:show", since: 2, media: acceptsJSON}},
			{put, operation{
				serve: updateResourceClass, action: "resource_classes:update", since: 2, media: sendsJSON, bodyBefore: 7,
			}},
			{remove, operation{serve: deleteResourceClass, action: "resource_classes:delete", since: 2}},
		}},
		{providers, []methodOperation{
			{get, operation{serve: listProviders, action: "resource_providers:list", media: acceptsJSON}},
			{post, operation{serve: createProvider, action: "resource_providers:create", media: sendsJSON}},
		}},
		{provider, []methodOperation{
			{get, operation{serve: showProvider, action: "resource_providers:show", media: acceptsJSON}},
			{remove, operation{serve: deleteProvider, action: "resource_providers:delete"}},
			{put, operation{serve: updateProvider, action: "resource_providers:update", media: sendsJSON}},
		}},
		{provider + "/inventories", []methodOperation{
			{get, operation{serve: listInventories, action: "resource_providers:inventories:list", media: acceptsJSON}},
			{post, operation{serve: createInventory, action: "resource_providers:inventories:create", media: sendsJSON}},
			{put, operation{serve: setInventories, action: "resource_providers:inventories:update", media: sendsJSON}},
			{remove, operation{
				serve: deleteInventories, action: "resource_providers:inventories:delete", since: 5, hidden: true,
			}},
		}},
		{provider + "/inventories/{resource_class}", []methodOperation{
			{get, operation{serve: showInventory, action: "resource_providers:inventories:show", media: acceptsJSON}},
			{put, operation{serve: updateInventory, action: "resource_providers:inventories:update", media: sendsJSON}},
			{remove, operation{serve: deleteInventory, action: "resource_providers:inventories:delete"}},
		}},
		{provider + "/usages", []methodOperation{
			{get, operation{serve: showProviderUsages, action: "resource_providers:usages", media: acceptsJSON}},
		}},
		{provider + "/aggregates", []methodOperation{
			{get, operation{
				serve: listAggregates, action: "resource_providers:aggregates:list", since: 1,
				media: acceptsJSON, mediaFirst: true,
			}},
			{put, operation{
				serve: setAggregates, action: "resource_providers:aggregates:update", since: 1,
				media: sendsJSON, mediaFirst: true,
			}},
		}},
		{provider + "/allocations", []methodOperation{
			{get, operation{
				serve: listProviderAllocations, action: "resource_providers:allocations:list", media: acceptsJSON,
			}},
		}},
		{provider + "/traits", []methodOperation{
			{get, operation{
				serve: listProviderTraits, action: "resource_providers:traits:list", since: 6, media: acceptsJSON,
			}},
			{put, operation{
				serve: setProviderTraits, action: "resource_providers:traits:update", since: 6, media: sendsJSON,
			}},
			{remove, operation{serve: deleteProviderTraits, action: "resource_providers:traits:delete", since: 6}},
		}},
		{"/allocations", []methodOperation{
			{post, operation{serve: manageAllocations, action: "allocations:manage", since: 13, media: sendsJSON}},
		}},
		{"/allocations/{consumer_uuid}", []methodOperation{
			{get, operation{serve: listConsumerAllocations, action: "allocations:list", media: acceptsJSON}},
			{put, operation{serve: setAllocations, action: "allocations:update", media: sendsJSON}},
			{remove, operation{serve: deleteAllocations, action: "allocations:delete"}},
		}},
		{"/allocation_candidates", []methodOperation{
			{get, operation{
				serve: listCandidates, action: "allocation_candidates:list", since: 10, media: acceptsJSON,
			}},
		}},
		{"/traits", []methodOperation{
			{get, operation{serve: listTraits, action: "traits:list", since: 6, media: acceptsJSON}},
		}},
		{"/traits/{name}", []methodOperation{
			{get, operation{serve: showTrait, action: "traits:show", since: 6}},
			{put, operation{serve: ensureTrait, action: "traits:update", since: 6}},
			{remove, operation{serve: deleteTrait, action: "traits:delete", since: 6}},
		}},
		{"/usages", []methodOperation{
			{get, operation{serve: showTotalUsages, since: 9, media: acceptsJSON}},
		}},
		{"/reshaper", []methodOperation{
			{post, operation{serve: reshape, action: "reshaper:reshape", since: 30, media: sendsJSON}},
		}},
	}
}

// call is one request to an operation.
type call struct {
	handler
	http.ResponseWriter
	request *http.Request
	version version
	query   queryValues
	caller  policy.Credentials
}

// dispatch runs the layers in front of the operations: the request ID, the
// microversion, and the router.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/deploy.py#L36-L99
func (h handler) dispatch(methods []methodOperation) http.Handler {
	allowed := make([]string, len(methods))
	for i, entry := range methods {
		allowed[i] = entry.method
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := h.newRequestID()
		w.Header().Set(requestIDHeader, requestID)
		if accept := strings.Join(r.Header.Values("Accept"), ","); accept == "" || accept == "*/*" {
			r = r.Clone(r.Context())
			r.Header.Set("Accept", jsonMedia)
		}
		negotiated, err := negotiate(r.Header)
		if err != nil {
			raised(err).write(w, r, unknownVersion, requestID)
			return
		}
		refuse := func(err error) { raised(err).write(w, r, negotiated, requestID) }
		if r.ContentLength > 0 && r.Header.Get("Content-Type") == "" {
			refused := badRequest("content-type header required when content-length > 0")
			refused.outside = true
			refuse(refused)
			return
		}
		if len(methods) == 0 {
			refuse(&apiError{status: http.StatusNotFound, outside: true})
			return
		}
		for _, entry := range methods {
			if entry.method != r.Method {
				continue
			}
			c := &call{
				handler: h, ResponseWriter: w, request: r, version: negotiated, query: parseQuery(r.URL.RawQuery),
			}
			if err := c.run(entry.operation); err != nil {
				refuse(err)
			}
			return
		}
		refuse(&apiError{
			status: http.StatusMethodNotAllowed, allow: strings.Join(allowed, ", "),
			detail: "The method specified is not allowed for this resource.",
		})
	})
}

func (c *call) run(op operation) error {
	media := func() error { return c.checkMedia(op.media) }
	if op.bodyBefore > 0 && c.version >= op.bodyBefore {
		media = func() error { return nil }
	}
	checks := []func() error{func() error { return c.checkVersion(op) }, media}
	if op.mediaFirst {
		checks[0], checks[1] = checks[1], checks[0]
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	if c.request.URL.Path != Path && c.request.URL.Path != Path+"/" {
		if err := c.identify(); err != nil {
			return err
		}
	}
	if op.action != "" {
		if err := c.authorize("placement:"+op.action, nil); err != nil {
			return err
		}
	}
	return op.serve(c)
}

func (c *call) checkVersion(op operation) error {
	if c.version >= op.since {
		return nil
	}
	if op.hidden {
		return &apiError{status: http.StatusMethodNotAllowed}
	}
	return &apiError{status: http.StatusNotFound}
}

func (c *call) checkMedia(check mediaCheck) error {
	switch check {
	case acceptsJSON:
		if !webob.Accepts(strings.Join(c.request.Header.Values("Accept"), ","), jsonMedia) {
			return notAcceptable("Only " + jsonMedia + " is provided")
		}
	case sendsJSON:
		sent, _, err := mime.ParseMediaType(c.request.Header.Get("Content-Type"))
		if err != nil {
			sent, _, _ = strings.Cut(c.request.Header.Get("Content-Type"), ";")
		}
		if sent == jsonMedia {
			return nil
		}
		if sent == "" {
			sent = "None"
		}
		return &apiError{
			status: http.StatusUnsupportedMediaType,
			detail: "The media type " + sent + " is not supported, use " + jsonMedia,
		}
	}
	return nil
}

func (c *call) identify() error {
	token, err := c.tokenContext(c.request.Header.Get("X-Auth-Token"))
	if err != nil {
		return err
	}
	c.caller = policy.Credentials{
		UserID: token.UserID, UserDomainID: token.UserDomainID,
		ProjectID: token.ProjectID, ProjectDomainID: token.ProjectDomainID, DomainID: token.DomainID,
	}
	if token.System {
		c.caller.SystemScope = "all"
	}
	for _, role := range token.Roles {
		c.caller.Roles = append(c.caller.Roles, role.Name)
	}
	return nil
}

func (c *call) authorize(action string, projectID *string) error {
	if reason := c.policy.Refusal(action, c.caller, projectID); reason != "" {
		return &apiError{status: http.StatusForbidden, detail: reason, outside: true}
	}
	return nil
}

func (c *call) path(name string) string {
	value := chi.URLParam(c.request, name)
	if decoded, err := url.PathUnescape(value); err == nil && c.request.URL.RawPath != "" {
		return decoded
	}
	return value
}

// body reads and validates the request body.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L69-L84
func (c *call) body(against schema) (any, error) {
	data, err := io.ReadAll(c.request.Body)
	if err != nil {
		return nil, badRequest("Malformed JSON: %s", err)
	}
	value, err := decode(data)
	if err != nil {
		return nil, badRequest("Malformed JSON: %s", err)
	}
	if message := against.check(value); message != "" {
		return nil, badRequest("JSON does not validate: %s", message)
	}
	return value, nil
}

func (c *call) objectBody(against schema) (*object, error) {
	value, err := c.body(against)
	if err != nil {
		return nil, err
	}
	document, ok := value.(*object)
	if !ok {
		return newObject(), nil
	}
	return document, nil
}

// modified sets the cache headers that microversion 1.15 added.
func (c *call) modified(at time.Time) {
	if c.version < 15 {
		return
	}
	if !at.IsZero() {
		c.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	}
	c.Header().Set("Cache-Control", "no-cache")
}

func (c *call) versionHeaders() {
	c.Header().Set(versionHeader, serviceType+" "+c.version.String())
	c.Header().Set("Vary", versionHeader)
}

func (c *call) write(status int, body any) error {
	data := encode(body)
	c.versionHeaders()
	c.Header().Set("Content-Type", jsonMedia)
	c.Header().Set("Content-Length", strconv.Itoa(len(data)))
	c.WriteHeader(status)
	_, _ = c.Write(data)
	return nil
}

func (c *call) empty(status int) error {
	c.versionHeaders()
	c.WriteHeader(status)
	return nil
}

func (c *call) located(path string) {
	c.Header().Set("Location", c.endpointURL(c.request, Path+path))
}

func encode(value any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// Only values that JSON can represent are written.
	_ = encoder.Encode(value)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

// showVersions answers without a token.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/root.py
func showVersions(c *call) error {
	c.modified(c.now())
	return c.write(http.StatusOK, map[string]any{"versions": []map[string]any{{
		"id": "v1.0", "max_version": maxVersion.String(), "min_version": "1.0", "status": "CURRENT",
		"links": []map[string]string{{"rel": "self", "href": ""}},
	}}})
}
