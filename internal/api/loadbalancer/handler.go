// Package loadbalancer serves the Octavia v2 API.
package loadbalancer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	CatalogPath   = "/load-balancer"
	requestHeader = "X-Openstack-Request-Id"
	maxBody       = 114688
)

type handler struct {
	service      *app.Service
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	newRequestID func() string
}

// call is one request with its caller and its paging arguments.
type call struct {
	*http.Request
	caller app.Credentials
	page   page
}

func (c call) id(name string) string { return chi.URLParam(c.Request, name) }

// Register serves the API under CatalogPath. The v2 and v2.0 roots, each with
// and without lbaas, reach the same controllers.
func Register(
	router chi.Router, service *app.Service,
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string, newRequestID func() string,
) {
	h := handler{
		service: service, tokenContext: tokenContext, endpointURL: endpointURL, newRequestID: newRequestID,
	}
	router = router.With(h.identify, acceptJSON)
	router.Get(CatalogPath, h.listVersions)
	router.Get(CatalogPath+"/", h.listVersions)
	for _, version := range []string{"/v2", "/v2.0"} {
		for _, root := range []string{version, version + "/lbaas"} {
			h.registerRoot(router, CatalogPath+root)
		}
	}
}

func (h handler) registerRoot(router chi.Router, root string) {
	const (
		balancer = "/loadbalancers/{balancerID}"
		listener = "/listeners/{listenerID}"
		pool     = "/pools/{poolID}"
		members  = pool + "/members"
		member   = members + "/{memberID}"
		monitor  = "/healthmonitors/{monitorID}"
		quota    = "/quotas/{projectID}"
	)
	route := func(method, path string, status int, run func(call) (any, error)) {
		served := h.serve(status, run)
		if strings.HasPrefix(path, members) {
			served = h.requirePool(served)
		}
		router.Method(method, root+path, served)
		router.Method(method, root+path+"/", served)
	}
	get := func(path string, run func(call) (any, error)) { route(http.MethodGet, path, http.StatusOK, run) }
	post := func(path string, run func(call) (any, error)) {
		route(http.MethodPost, path, http.StatusCreated, run)
	}
	put := func(path string, run func(call) (any, error)) { route(http.MethodPut, path, http.StatusOK, run) }
	remove := func(path string, run func(call) (any, error)) {
		route(http.MethodDelete, path, http.StatusNoContent, run)
	}

	get("", func(call) (any, error) { return "v2", nil })
	get("/loadbalancers", h.listBalancers)
	post("/loadbalancers", h.createBalancer)
	get(balancer, h.getBalancer)
	put(balancer, h.updateBalancer)
	remove(balancer, h.deleteBalancer)
	get(balancer+"/status", h.balancerStatus)
	get(balancer+"/statuses", h.balancerStatus)
	get(balancer+"/stats", h.balancerStats)
	route(http.MethodPut, balancer+"/failover", http.StatusAccepted, h.failoverBalancer)

	get("/listeners", h.listListeners)
	post("/listeners", h.createListener)
	get(listener, h.getListener)
	put(listener, h.updateListener)
	remove(listener, h.deleteListener)
	get(listener+"/stats", h.listenerStats)

	get("/pools", h.listPools)
	post("/pools", h.createPool)
	get(pool, h.getPool)
	put(pool, h.updatePool)
	remove(pool, h.deletePool)

	get(members, h.listMembers)
	post(members, h.createMember)
	route(http.MethodPut, members, http.StatusAccepted, h.replaceMembers)
	get(member, h.getMember)
	put(member, h.updateMember)
	remove(member, h.deleteMember)

	get("/healthmonitors", h.listMonitors)
	post("/healthmonitors", h.createMonitor)
	get(monitor, h.getMonitor)
	put(monitor, h.updateMonitor)
	remove(monitor, h.deleteMonitor)

	get("/quotas", h.listQuotas)
	get(quota, h.getQuota)
	get(quota+"/default", h.defaultQuota)
	route(http.MethodPut, quota, http.StatusAccepted, h.updateQuota)
	route(http.MethodDelete, quota, http.StatusAccepted, h.deleteQuota)

	get("/providers", h.listProviders)
}

func (h handler) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(requestHeader, h.newRequestID())
		next.ServeHTTP(w, r)
	})
}

// acceptJSON refuses clients that do not take the only format Octavia writes.
func acceptJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !webob.Accepts(strings.Join(r.Header.Values("Accept"), ","), "application/json") {
			writeJSON(w, http.StatusNotAcceptable, body{"errors": []body{{
				"status": http.StatusNotAcceptable, "title": "Not Acceptable",
				"detail":     "Only content type application/json is accepted.",
				"request_id": w.Header().Get(requestHeader),
			}}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h handler) serve(status int, run func(call) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		current := call{Request: r}
		token, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
		if err != nil {
			writeRoutingError(w, r, http.StatusUnauthorized, "Unauthorized",
				"This server could not verify that you are authorized to access the document you requested.", "")
			return
		}
		current.caller = credentials(token)
		if r.Method == http.MethodGet {
			if current.page, err = readPage(r.URL.Query()); err != nil {
				writeError(w, err)
				return
			}
		}
		response, err := run(current)
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			webob.Write(w, r, http.StatusRequestEntityTooLarge, "Request is too large.", "")
		case err != nil:
			writeError(w, err)
		case response == nil:
			w.WriteHeader(status)
		default:
			writeJSON(w, status, response)
		}
	}
}

// requirePool answers for an unknown pool before anything else is read, as
// Octavia's routing does.
func (h handler) requirePool(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "poolID")
		if !h.service.HasPool(id) {
			writeRoutingError(w, r, http.StatusNotFound, "Bad Request",
				"The server could not comply with the request since it is either malformed or otherwise incorrect.",
				"Pool "+id+" not found.")
			return
		}
		next(w, r)
	}
}

func credentials(token appidentity.TokenContext) app.Credentials {
	caller := app.Credentials{
		UserID: token.UserID, UserDomainID: token.UserDomainID,
		ProjectID: token.ProjectID, ProjectDomainID: token.ProjectDomainID,
		DomainID: token.DomainID, System: token.System,
	}
	for _, role := range token.Roles {
		caller.Roles = append(caller.Roles, role.Name)
	}
	return caller
}

// readValue reads the wrapped value of a request body. The argument is the
// name of the controller parameter, which WSME puts in its messages.
func readValue(r *http.Request, argument, name string) (any, error) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &clientError{message: `Missing argument: "` + argument + `"`}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return nil, &clientError{message: "Request is not in valid JSON format"}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, &clientError{message: "Request is not in valid JSON format"}
	}
	keep := func(value any, _ string) (any, string, error) { return value, "", nil }
	wrapper, err := decode(document, argument, []attribute{required(name, keep)})
	if err != nil {
		return nil, err
	}
	if wrapper[name] == nil {
		return nil, inputError(name, nil, "Mandatory field missing.")
	}
	return wrapper[name], nil
}

func readObject(r *http.Request, argument, name string, attributes []attribute) (object, error) {
	value, err := readValue(r, argument, name)
	if err != nil {
		return nil, err
	}
	return decode(value, argument+"."+name, attributes)
}

func (h handler) list(
	c call, resources collection, name string, items []body,
) (any, error) {
	entries, links, err := resources.paginate(c.Request, c.page, items, h.endpointURL)
	if err != nil {
		return nil, err
	}
	return body{name: entries, name + "_links": links}, nil
}

func show(c call, name string, item body) any {
	return body{name: selectFields([]body{item}, c.page.fields)[0]}
}

// Unrouted answers requests that match no route or method.
func Unrouted(newRequestID func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(requestHeader, newRequestID())
		writeRoutingError(w, r, http.StatusNotFound, "Not Found", "The resource could not be found.", "")
	})
}
