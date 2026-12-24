// Package keymanager serves the Key Manager v1 API.
package keymanager

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	// Path is the service root, which clients extend with the API version.
	Path   = "/key-manager"
	v1Path = Path + "/v1"

	requestIDHeader = "X-Openstack-Request-Id"
)

type handler struct {
	service      *app.Service
	policy       *app.Policy
	now          func() time.Time
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	challenge    func(*http.Request) string
}

// call is one authenticated request with the resource that its path names.
type call struct {
	*handler
	w         http.ResponseWriter
	r         *http.Request
	caller    policy.Credentials
	version   int
	secret    domain.Secret
	container domain.Container
	order     domain.Order
}

// action serves one method. Its checks run in Barbican's order: Accept header,
// policy, request content type, then the request itself.
type action struct {
	operation string
	// offers lists the media types that Accept may select, JSON when empty.
	offers       []string
	allowed      func(*call) bool
	contentTypes []string
	serve        func(*call) error
}

type methods map[string]action

// otherMethods is the entry for every method that a resource does not list.
const otherMethods = ""

// Register serves the API behind authentication, which the router provides.
func Register(
	router chi.Router, service *app.Service, enforcer *app.Policy, now func() time.Time,
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string, challenge func(*http.Request) string,
	requestID func() string,
) {
	h := &handler{
		service: service, policy: enforcer, now: now,
		tokenContext: tokenContext, endpointURL: endpointURL, challenge: challenge,
	}
	router = router.With(identifyRequests(requestID))
	route := func(path string, lookup func(*call) error, served methods) {
		handle := h.authenticated(lookup, served)
		router.HandleFunc(v1Path+path, handle)
		router.HandleFunc(v1Path+path+"/", handle)
	}

	h.registerVersions(router)
	route("", nil, methods{http.MethodGet: showVersion})
	route("/secrets", nil, methods{http.MethodGet: listSecrets, http.MethodPost: createSecret})
	route("/secrets/{secretID}", findSecret, methods{
		http.MethodGet: showSecret, http.MethodPut: storePayload, http.MethodDelete: deleteSecret,
	})
	route("/secrets/{secretID}/payload", findSecret, methods{
		http.MethodGet: showPayload, otherMethods: refusePayloadMethod,
	})
	route("/secrets/{secretID}/metadata", findSecret, methods{
		http.MethodGet: showMetadata, http.MethodPut: replaceMetadata, http.MethodPost: createMetadatum,
	})
	route("/secrets/{secretID}/metadata/{key}", findMetadatum, methods{
		http.MethodGet: showMetadatum, http.MethodPut: updateMetadatum, http.MethodDelete: deleteMetadatum,
	})
	route("/secrets/{secretID}/acl", findSecret, secretACLMethods)
	route("/secrets/{secretID}/consumers", findSecret, methods{
		http.MethodGet: listSecretConsumers, http.MethodPost: createSecretConsumer,
		http.MethodDelete: deleteSecretConsumer,
	})
	route("/secrets/{secretID}/consumers/{consumerID}", findSecretConsumer,
		methods{http.MethodGet: showSecretConsumer})
	route("/containers", nil, methods{
		http.MethodGet: listContainers, http.MethodPost: createContainer, otherMethods: {offers: jsonOnly},
	})
	route("/containers/{containerID}", findContainer, methods{
		http.MethodGet: showContainer, http.MethodDelete: deleteContainer, otherMethods: {offers: jsonOnly},
	})
	route("/containers/{containerID}/secrets", findContainer, methods{
		http.MethodPost: addContainerSecret, http.MethodDelete: removeContainerSecret,
	})
	route("/containers/{containerID}/acl", findContainer, containerACLMethods)
	route("/containers/{containerID}/consumers", findContainer, methods{
		http.MethodGet: listContainerConsumers, http.MethodPost: createContainerConsumer,
		http.MethodDelete: deleteContainerConsumer,
	})
	route("/containers/{containerID}/consumers/{consumerID}", findContainerConsumer,
		methods{http.MethodGet: showContainerConsumer})
	route("/orders", nil, methods{
		http.MethodGet: listOrders, http.MethodPost: createOrder, http.MethodPut: updateOrders,
	})
	route("/orders/{orderID}", findOrder, methods{
		http.MethodGet: showOrder, http.MethodDelete: deleteOrder,
	})
	route("/quotas", nil, methods{http.MethodGet: showQuotas})
	route("/project-quotas", nil, methods{http.MethodGet: listProjectQuotas})
	route("/project-quotas/{projectID}", nil, methods{
		http.MethodGet: showProjectQuotas, http.MethodPut: setProjectQuotas, http.MethodDelete: deleteProjectQuotas,
	})
	route("/transport_keys", nil, methods{
		http.MethodGet: listTransportKeys, http.MethodPost: createTransportKey,
	})
	route("/transport_keys/{transportKeyID}", checkTransportKeyID, methods{
		http.MethodGet: showTransportKey, http.MethodDelete: deleteTransportKey,
	})
	route("/secrets/{secretID}/secret-store/{storeID}", findMigratedSecret, methods{http.MethodPut: migrateSecret})
	route("/secret-stores", nil, methods{http.MethodGet: listSecretStores})
	route("/secret-stores/global-default", nil, methods{otherMethods: showDefaultSecretStore})
	route("/secret-stores/preferred", nil, methods{otherMethods: showPreferredSecretStore})
	router.HandleFunc(v1Path+"/secret-stores/*", h.authenticated(refuseSecretStores, nil))
	router.HandleFunc(v1Path+"/secrets/{secretID}/*", h.authenticated(refuseSecretPath, nil))
	router.HandleFunc(v1Path+"/*", h.authenticated(refusePath, nil))
}

func identifyRequests(requestID func() string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(requestIDHeader, requestID())
			next.ServeHTTP(w, r)
		})
	}
}

// Pecan falls back to the GET handler of the v1 root, which takes no further
// segments. Without a handler for the method, the error has no description.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/routing.py#L260-L268
func refusePath(c *call) error {
	if c.r.Method != http.MethodGet {
		return undescribed(http.StatusNotFound)
	}
	if !acceptable(c.r, versionTypes) {
		return refuseMedia(c.r)
	}
	return abort(http.StatusNotFound, "")
}

func refuseSecretPath(c *call) error {
	if err := findSecret(c); err != nil {
		return err
	}
	return abort(http.StatusNotFound, "")
}

// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py#L748-L764
const unauthorizedExplanation = "This server could not verify that you are authorized to\r\n" +
	"access the document you requested.  Either you supplied the\r\n" +
	"wrong credentials (e.g., bad password), or your browser\r\n" +
	"does not understand how to supply the credentials required.\r\n"

func (h *handler) authenticated(lookup func(*call) error, served methods) http.HandlerFunc {
	others := served.others()
	return func(w http.ResponseWriter, r *http.Request) {
		token, err := h.tokenContext(r.Header.Get("X-Auth-Token"))
		if err != nil || token.ProjectID == "" {
			w.Header().Set("WWW-Authenticate", h.challenge(r))
			webob.Write(w, r, http.StatusUnauthorized, unauthorizedExplanation, "")
			return
		}
		version, ok := negotiateVersion(w, r)
		if !ok {
			return
		}
		c := &call{handler: h, w: w, r: r, version: version, caller: credentials(token)}
		if lookup != nil {
			if err := lookup(c); err != nil {
				c.fail("", err)
				return
			}
		}
		action, ok := served[r.Method]
		if !ok {
			action = others
		}
		if err := action.run(c); err != nil {
			c.fail(action.operation, err)
		}
	}
}

// others refuses every method that the resource does not list, unless its
// entry for them has a handler of its own.
func (m methods) others() action {
	refusal := m[otherMethods]
	if refusal.serve != nil {
		return refusal
	}
	if refusal.offers == nil {
		refusal.offers = []string{"text/html"}
	}
	var allowed []string
	for method := range m {
		if method != otherMethods {
			allowed = append(allowed, method)
		}
	}
	slices.Sort(allowed)
	refusal.serve = func(c *call) error {
		c.w.Header().Set("Allow", strings.Join(allowed, ", "))
		return abort(http.StatusMethodNotAllowed, "")
	}
	return refusal
}

func (a action) run(c *call) error {
	if !acceptable(c.r, a.offers) {
		return refuseMedia(c.r)
	}
	if a.allowed != nil && !a.allowed(c) {
		return &fault{status: http.StatusForbidden, kind: refused}
	}
	if a.contentTypes != nil && !acceptsContentType(c.r, a.contentTypes) {
		return unsupportedContentType(a.contentTypes)
	}
	return a.serve(c)
}

func credentials(token appidentity.TokenContext) policy.Credentials {
	roles := make([]string, len(token.Roles))
	for i, role := range token.Roles {
		roles[i] = role.Name
	}
	return policy.Credentials{
		UserID: token.UserID, UserDomainID: token.UserDomainID,
		ProjectID: token.ProjectID, ProjectDomainID: token.ProjectDomainID, Roles: roles,
	}
}

func allow(name string) func(*call) bool {
	return func(c *call) bool { return c.policy.Allows(name, c.caller) }
}

func allowSecret(name string) func(*call) bool {
	return func(c *call) bool { return c.policy.AllowsSecret(name, c.caller, c.secret) }
}

func allowContainer(name string) func(*call) bool {
	return func(c *call) bool { return c.policy.AllowsContainer(name, c.caller, c.container) }
}

func allowOrder(name string) func(*call) bool {
	return func(c *call) bool { return c.policy.AllowsOrder(name, c.caller, c.order) }
}

func (c *call) param(name string) string {
	value := chi.URLParam(c.r, name)
	if c.r.URL.RawPath != "" {
		value, _ = url.PathUnescape(value)
	}
	return value
}

// ref is the URL of a resource below the v1 root.
func (c *call) ref(segments ...string) string {
	return c.endpointURL(c.r, v1Path+"/"+strings.Join(segments, "/"))
}

// Barbican looks up only the lowercase version 4 UUIDs that it generates.
var uuid4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func isUUID4(value string) bool { return uuid4Pattern.MatchString(value) }

func isoformat(value time.Time) string {
	if value.Nanosecond()/int(time.Microsecond) == 0 {
		return value.UTC().Format("2006-01-02T15:04:05")
	}
	return value.UTC().Format("2006-01-02T15:04:05.000000")
}

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return isoformat(*value)
}
