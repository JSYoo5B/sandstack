// Package loadbalancer serves the Octavia v2 API.
package loadbalancer

import (
	"errors"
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
		policy   = "/l7policies/{l7PolicyID}"
		rules    = policy + "/rules"
		rule     = rules + "/{l7RuleID}"
		monitor  = "/healthmonitors/{monitorID}"
		quota    = "/quotas/{projectID}"
	)
	route := func(method, path string, status int, run func(call) (any, error)) {
		served := h.serve(status, path, run)
		switch {
		case strings.HasPrefix(path, members):
			served = requireParent("Pool", "poolID", h.service.HasPool, served)
		case strings.HasPrefix(path, rules):
			served = requireParent("L7Policy", "l7PolicyID", h.service.HasL7Policy, served)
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
	get(balancer+"/{fields}", narrowed(h.getBalancer))
	put(balancer, h.updateBalancer)
	remove(balancer, h.deleteBalancer)
	remove(balancer+"/{cascade}", h.deleteBalancerByPath)
	get(balancer+"/status", h.balancerStatus)
	get(balancer+"/statuses", h.balancerStatus)
	get(balancer+"/stats", h.balancerStats)
	route(http.MethodPut, balancer+"/failover", http.StatusAccepted, h.failoverBalancer)
	// Octavia's failover controller inherits these from the load balancers.
	get(balancer+"/failover", h.listBalancers)
	post(balancer+"/failover", h.createBalancer)

	get("/listeners", h.listListeners)
	post("/listeners", h.createListener)
	get(listener, h.getListener)
	get(listener+"/{fields}", narrowed(h.getListener))
	put(listener, h.updateListener)
	remove(listener, h.deleteListener)
	get(listener+"/stats", h.listenerStats)

	get("/pools", h.listPools)
	post("/pools", h.createPool)
	get(pool, h.getPool)
	get(pool+"/{fields}", narrowed(h.getPool))
	put(pool, h.updatePool)
	remove(pool, h.deletePool)

	get(members, h.listMembers)
	post(members, h.createMember)
	route(http.MethodPut, members, http.StatusAccepted, h.replaceMembers)
	get(member, h.getMember)
	get(member+"/{fields}", narrowed(h.getMember))
	put(member, h.updateMember)
	remove(member, h.deleteMember)

	get("/healthmonitors", h.listMonitors)
	post("/healthmonitors", h.createMonitor)
	get(monitor, h.getMonitor)
	get(monitor+"/{fields}", narrowed(h.getMonitor))
	put(monitor, h.updateMonitor)
	remove(monitor, h.deleteMonitor)

	get("/l7policies", h.listL7Policies)
	post("/l7policies", h.createL7Policy)
	get(policy, h.getL7Policy)
	get(policy+"/{fields}", narrowed(h.getL7Policy))
	put(policy, h.updateL7Policy)
	remove(policy, h.deleteL7Policy)

	get(rules, h.listL7Rules)
	post(rules, h.createL7Rule)
	get(rule, h.getL7Rule)
	get(rule+"/{fields}", narrowed(h.getL7Rule))
	put(rule, h.updateL7Rule)
	remove(rule, h.deleteL7Rule)

	get("/quotas", h.listQuotas)
	get(quota, h.getQuota)
	get(quota+"/default", h.defaultQuota)
	route(http.MethodPut, quota, http.StatusAccepted, h.updateQuota)
	route(http.MethodDelete, quota, http.StatusAccepted, h.deleteQuota)

	get("/providers", h.listProviders)
	for _, kind := range offeringKinds {
		offering, profile := "/"+kind.collection+"/{id}", "/"+kind.profiles+"/{id}"
		get("/providers/{provider}/"+kind.capabilities, h.listCapabilities(kind))
		get("/"+kind.collection, h.listOfferings(kind))
		post("/"+kind.collection, h.createOffering(kind))
		get(offering, h.getOffering(kind))
		get(offering+"/{fields}", narrowed(h.getOffering(kind)))
		put(offering, h.updateOffering(kind))
		remove(offering, h.deleteOffering(kind))
		get("/"+kind.profiles, h.listProfiles(kind))
		post("/"+kind.profiles, h.createProfile(kind))
		get(profile, h.getProfile(kind))
		get(profile+"/{fields}", narrowed(h.getProfile(kind)))
		put(profile, h.updateProfile(kind))
		remove(profile, h.deleteProfile(kind))
	}
}

func (h handler) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(requestHeader, h.newRequestID())
		next.ServeHTTP(w, r)
	})
}

// acceptJSON refuses clients that do not take the only format Octavia writes.
// Pecan replaces the body that Octavia gives the refusal.
//
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/common/hooks.py#L49-L58
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L683-L704
func acceptJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !webob.Accepts(strings.Join(r.Header.Values("Accept"), ","), "application/json") {
			writeRoutingError(w, http.StatusNotAcceptable, "Not Acceptable",
				"Only content type application/json is accepted.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h handler) serve(status int, path string, run func(call) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		current := call{Request: r}
		token, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
		if err != nil {
			writeRoutingError(w, http.StatusUnauthorized, "Unauthorized", "")
			return
		}
		current.caller = credentials(token)
		if r.Method == http.MethodGet {
			if current.page, err = readPage(webob.Query(r.URL.RawQuery)); err != nil {
				writeError(w, err)
				return
			}
		}
		if err := refuseUnknownArguments(r, path); err != nil {
			writeError(w, err)
			return
		}
		response, err := run(current)
		var empty *emptyWrapper
		if errors.As(err, &empty) {
			err = h.service.RefuseEmptyBody(current.caller, emptyBody(r, empty))
		}
		switch {
		case err != nil:
			writeRequestError(w, r, err)
		case response == nil:
			w.WriteHeader(status)
		default:
			writeJSON(w, status, response)
		}
	}
}

func writeRequestError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errViewOnly) {
		w.Header().Set("Allow", http.MethodGet)
		writeRoutingError(w, http.StatusMethodNotAllowed, "Method Not Allowed", "")
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		webob.Write(w, r, http.StatusRequestEntityTooLarge, "Request is too large.", "")
		return
	}
	writeError(w, err)
}

// requireParent answers for an unknown parent before anything else is read, as
// Octavia's routing does.
func requireParent(resource, parameter string, exists func(string) bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, parameter)
		if !exists(id) {
			writeParentNotFound(w, resource, id)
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

// markedBy supplies the resource of a list marker that the list may leave out,
// such as one of another project.
func markedBy[T any](c call, find func(id string) (T, bool), render func(T) body) call {
	if c.page.marker == "" {
		return c
	}
	if marked, found := find(c.page.marker); found {
		c.page.unlisted = render(marked)
	}
	return c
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
