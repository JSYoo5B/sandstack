package identity

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const identityPath = "/identity/v3"

type CatalogEntry = domainidentity.CatalogEntry

// KeystoneCatalogEntry has an internal endpoint too, because auth_token looks
// for Identity at that interface unless it is configured otherwise.
//
// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_opts.py#L42-L47
func KeystoneCatalogEntry() CatalogEntry {
	return CatalogEntry{
		ServiceID:          "f67f532d68cc4616bc5b81a6eb84ab7f",
		EndpointID:         "9a077ab4b7f0463b95f1baccde36b964",
		InternalEndpointID: "5c1e8d5f3b9a4f0e8d27c64a1b7e90f3",
		Type:               "identity",
		Name:               "keystone",
		Path:               identityPath,
	}
}

type handler struct {
	service     *appidentity.Service
	endpointURL func(*http.Request, string) string
}

func Register(
	router chi.Router,
	service *appidentity.Service,
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) {
	h := handler{service: service, endpointURL: endpointURL}
	router = router.With(keystoneResponseHeaders(newRequestID))
	for _, register := range []func(chi.Router, handler){
		registerVersions,
		withSubjectCheck(registerRevocations),
		registerRetiredPKI,
		registerAuth,
		registerProjects,
		registerProjectAdministration,
		registerDomains,
		registerUsers,
		registerGroups,
		registerApplicationCredentials,
		registerAccessRules,
		registerCredentials,
		withSubjectCheck(registerRegions),
		withSubjectCheck(registerCatalog),
		registerRoles,
		registerGrants,
		registerRoleAssignments,
		withSubjectCheck(registerEndpointFilter),
		withSubjectCheck(registerPolicies),
		registerTrusts,
		withSubjectCheck(registerRegisteredLimits),
		registerLimits,
		withSubjectCheck(registerDomainConfigs),
		withSubjectCheck(registerConsumers),
		registerOAuth1,
		registerOAuth2,
		registerSignedTokens,
		withSubjectCheck(registerMappings),
		withSubjectCheck(registerFederationProviders),
		withSubjectCheck(registerFederationServiceProviders),
		registerSAML2Metadata,
		registerFederationAuth,
	} {
		register(router, h)
	}
}

func getAndHead(router chi.Router, path string, handle http.HandlerFunc) {
	router.Get(path, handle)
	router.Head(path, handle)
}

func registerAuth(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	authPath := identityPath + "/auth"
	router.Post(authPath+"/tokens", h.issueToken)
	getAndHead(router, authPath+"/tokens", h.getToken)
	router.Delete(authPath+"/tokens", h.revokeToken)
	getAndHead(subject, authPath+"/catalog", h.getCatalog)
	getAndHead(subject, authPath+"/projects", h.listTokenProjects)
	getAndHead(subject, authPath+"/domains", h.listTokenDomains)
	getAndHead(subject, identityPath+"/OS-FEDERATION/projects", h.listTokenProjects)
	getAndHead(subject, identityPath+"/OS-FEDERATION/domains", h.listTokenDomains)
	getAndHead(subject, authPath+"/system", h.listTokenSystem)
}

func registerProjects(router chi.Router, h handler) {
	projectsPath := identityPath + "/projects"
	projectPath := projectsPath + "/{projectID}"
	router.Post(projectsPath, h.createProject)
	getAndHead(router, projectPath, h.getProject)
	router.Delete(projectPath, h.deleteProject)
	getAndHead(router, projectPath+"/tags", h.listProjectTags)
}

func registerUsers(router chi.Router, h handler) {
	list := router.With(h.checkSubject(appidentity.SubjectUnlessDomainScoped))
	usersPath := identityPath + "/users"
	userPath := usersPath + "/{userID}"
	router.Post(usersPath, h.createUser)
	getAndHead(list, usersPath, h.listUsers)
	getAndHead(router, userPath, h.getUser)
	router.Patch(userPath, h.updateUser)
	router.Delete(userPath, h.deleteUser)
	router.Delete(userPath+"/tokens", h.revokeUserTokens)
	router.Post(userPath+"/password", h.changePassword)
	refusePostOnlyRead(router, userPath+"/password")
	getAndHead(router, userPath+"/groups", h.listUserGroups)
	getAndHead(router, userPath+"/projects", h.listUserProjects)
}

func registerApplicationCredentials(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	credentialsPath := identityPath + "/users/{userID}/application_credentials"
	subject.Post(credentialsPath, h.createApplicationCredential)
	getAndHead(subject, credentialsPath, h.listApplicationCredentials)
	getAndHead(router, credentialsPath+"/{credentialID}", h.getApplicationCredential)
	router.Delete(credentialsPath+"/{credentialID}", h.deleteApplicationCredential)
}

func registerCredentials(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	ec2Path := identityPath + "/users/{userID}/credentials/OS-EC2"
	router.Post(ec2Path, h.createEC2Credential)
	getAndHead(subject, ec2Path, h.listEC2Credentials)
	getAndHead(router, ec2Path+"/{credentialID}", h.getEC2Credential)
	router.Delete(ec2Path+"/{credentialID}", h.deleteEC2Credential)
	credentialPath := identityPath + "/credentials"
	router.Post(credentialPath, h.createCredential)
	getAndHead(router.With(h.checkSubject(appidentity.SubjectWhenSystemScoped)), credentialPath, h.listCredentials)
	getAndHead(router, credentialPath+"/{credentialID}", h.getCredential)
	router.Patch(credentialPath+"/{credentialID}", h.updateCredential)
	router.Delete(credentialPath+"/{credentialID}", h.deleteCredential)
}

func keystoneResponseHeaders(newRequestID func() string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Vary", "X-Auth-Token")
			if w.Header().Get("X-Openstack-Request-Id") == "" {
				w.Header().Set("X-Openstack-Request-Id", newRequestID())
			}
			next.ServeHTTP(w, r)
		})
	}
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/auth_context.py
func AuthorizeCallers(
	service *appidentity.Service,
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) func(http.Handler) http.Handler {
	h := handler{service: service, endpointURL: endpointURL}
	return func(next http.Handler) http.Handler {
		refuse := func(err error) http.Handler {
			return keystoneResponseHeaders(newRequestID)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h.writeServiceError(w, r, err, "", unexpectedMessage)
			}))
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if token := authToken(r); token != "" {
				if err := h.service.AuthorizeCaller(token); err != nil {
					refuse(err).ServeHTTP(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type errorResponse struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code     int       `json:"code"`
	Title    string    `json:"title"`
	Message  string    `json:"message"`
	Identity *struct{} `json:"identity,omitempty"`
}

const (
	unauthorizedMessage = "The request you have made requires authentication."
	unexpectedMessage   = "An unexpected error prevented the server from fulfilling your request."
)

func (h handler) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Keystone uri=\""+h.endpointURL(r, identityPath)+"\"")
	}
	writeJSON(w, r, status, errorResponse{Error: errorDetail{
		Code: status, Title: http.StatusText(status), Message: message,
	}})
}

func (h handler) writeAuthenticationError(w http.ResponseWriter, r *http.Request, message string) {
	w.Header().Set("WWW-Authenticate", "Keystone uri=\""+h.endpointURL(r, identityPath)+"\"")
	writeJSON(w, r, http.StatusUnauthorized, errorResponse{Error: errorDetail{
		Code: http.StatusUnauthorized, Title: http.StatusText(http.StatusUnauthorized), Message: message,
		Identity: &struct{}{},
	}})
}

func (h handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error, action, failure string) {
	var authentication appidentity.AuthenticationError
	var forbidden appidentity.ForbiddenActionError
	var refused appidentity.RefusedError
	var notFound appidentity.NotFoundError
	var missing appidentity.MissingError
	var dependency appidentity.SubjectTokenError
	var invalid appidentity.ValidationError
	var conflict appidentity.ConflictError
	var marker appidentity.MarkerNotFoundError
	switch {
	case errors.As(err, &authentication):
		h.writeError(w, r, http.StatusUnauthorized, authentication.Error())
	case errors.Is(err, appidentity.ErrInvalidToken):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
	case errors.As(err, &forbidden):
		h.writeError(w, r, http.StatusForbidden, forbidden.Error())
	case errors.As(err, &refused):
		h.writeError(w, r, http.StatusForbidden, refused.Error())
	case errors.Is(err, appidentity.ErrForbidden):
		h.writeError(w, r, http.StatusForbidden,
			"You are not authorized to perform the requested action: "+action+".")
	case errors.As(err, &marker):
		h.writeError(w, r, http.StatusNotFound, marker.Error())
	case errors.As(err, &notFound):
		h.writeError(w, r, http.StatusNotFound, notFound.Error())
	case errors.As(err, &missing):
		h.writeError(w, r, http.StatusNotFound, missing.Error())
	case errors.As(err, &dependency):
		h.writeError(w, r, http.StatusNotFound, dependency.Message)
	case errors.As(err, &invalid):
		h.writeError(w, r, http.StatusBadRequest, invalid.Error())
	case errors.As(err, &conflict):
		h.writeError(w, r, http.StatusConflict, conflict.Error())
	case errors.Is(err, appidentity.ErrUnexpected):
		h.writeError(w, r, http.StatusInternalServerError, unexpectedMessage)
	default:
		h.writeError(w, r, http.StatusInternalServerError, failure)
	}
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		// The response has already started, so a write failure cannot be retried.
		_ = json.NewEncoder(w).Encode(body)
	}
}
