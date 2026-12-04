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

func KeystoneCatalogEntry() CatalogEntry {
	return CatalogEntry{
		ServiceID:  "f67f532d68cc4616bc5b81a6eb84ab7f",
		EndpointID: "9a077ab4b7f0463b95f1baccde36b964",
		Type:       "identity",
		Name:       "keystone",
		Path:       identityPath,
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
	router = router.With(keystoneResponseHeaders(newRequestID))
	h := handler{service: service, endpointURL: endpointURL}
	for _, register := range []func(chi.Router, handler){
		registerAuth,
		registerProjects,
		registerDomains,
		registerUsers,
		registerGroups,
		registerApplicationCredentials,
		registerCredentials,
		registerRegions,
		registerRoles,
		registerPlaceholders,
	} {
		register(router, h)
	}
}

func getAndHead(router chi.Router, path string, handle http.HandlerFunc) {
	router.Get(path, handle)
	router.Head(path, handle)
}

func registerAuth(router chi.Router, h handler) {
	authPath := identityPath + "/auth"
	router.Post(authPath+"/tokens", h.issueToken)
	getAndHead(router, authPath+"/tokens", h.getToken)
	router.Delete(authPath+"/tokens", h.revokeToken)
	getAndHead(router, authPath+"/catalog", h.getCatalog)
	getAndHead(router, authPath+"/projects", h.listTokenProjects)
	getAndHead(router, authPath+"/domains", h.listTokenDomains)
	getAndHead(router, authPath+"/system", h.listTokenSystem)
}

func registerProjects(router chi.Router, h handler) {
	projectsPath := identityPath + "/projects"
	projectPath := projectsPath + "/{projectID}"
	router.Post(projectsPath, h.createProject)
	getAndHead(router, projectPath, h.getProject)
	router.Delete(projectPath, h.deleteProject)
	getAndHead(router, projectPath+"/tags", h.listProjectTags)
	grantPath := projectPath + "/users/{userID}/roles/{roleID}"
	router.Put(grantPath, h.createProjectUserGrant)
	router.Delete(grantPath, h.deleteProjectUserGrant)
}

func registerDomains(router chi.Router, h handler) {
	getAndHead(router, identityPath+"/domains/{domainID}", h.getDomain)
}

func registerUsers(router chi.Router, h handler) {
	usersPath := identityPath + "/users"
	userPath := usersPath + "/{userID}"
	router.Post(usersPath, h.createUser)
	getAndHead(router, userPath, h.getUser)
	router.Delete(userPath, h.deleteUser)
	router.Post(userPath+"/password", h.changePassword)
	getAndHead(router, userPath+"/groups", h.listUserGroups)
	getAndHead(router, userPath+"/projects", h.listUserProjects)
}

func registerApplicationCredentials(router chi.Router, h handler) {
	credentialsPath := identityPath + "/users/{userID}/application_credentials"
	router.Post(credentialsPath, h.createApplicationCredential)
	getAndHead(router, credentialsPath, h.listApplicationCredentials)
	getAndHead(router, credentialsPath+"/{credentialID}", h.getApplicationCredential)
	router.Delete(credentialsPath+"/{credentialID}", h.deleteApplicationCredential)
}

func registerCredentials(router chi.Router, h handler) {
	ec2Path := identityPath + "/users/{userID}/credentials/OS-EC2"
	router.Post(ec2Path, h.createEC2Credential)
	getAndHead(router, ec2Path, h.listEC2Credentials)
	getAndHead(router, ec2Path+"/{credentialID}", h.getEC2Credential)
	router.Delete(ec2Path+"/{credentialID}", h.deleteEC2Credential)
	credentialPath := identityPath + "/credentials"
	getAndHead(router, credentialPath, h.listCredentials)
	getAndHead(router, credentialPath+"/{credentialID}", h.getCredential)
	router.Delete(credentialPath+"/{credentialID}", h.deleteCredential)
}

func registerRegions(router chi.Router, h handler) {
	regionPath := identityPath + "/regions"
	getAndHead(router, regionPath, h.listRegions)
	getAndHead(router, regionPath+"/{regionID}", h.getRegion)
}

func registerRoles(router chi.Router, h handler) {
	getAndHead(router, identityPath+"/roles/{roleID}", h.getRole)
}

func keystoneResponseHeaders(newRequestID func() string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Vary", "X-Auth-Token")
			w.Header().Set("X-Openstack-Request-Id", newRequestID())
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
	unauthorizedMessage   = "The request you have made requires authentication."
	notImplementedMessage = "The action you have requested has not been implemented."
	unexpectedMessage     = "An unexpected error prevented the server from fulfilling your request."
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
	var forbidden appidentity.ForbiddenActionError
	var refused appidentity.RefusedError
	var notFound appidentity.NotFoundError
	var invalid appidentity.ValidationError
	var conflict appidentity.ConflictError
	switch {
	case errors.Is(err, appidentity.ErrInvalidToken):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
	case errors.As(err, &forbidden):
		h.writeError(w, r, http.StatusForbidden, forbidden.Error())
	case errors.As(err, &refused):
		h.writeError(w, r, http.StatusForbidden, refused.Error())
	case errors.Is(err, appidentity.ErrForbidden):
		h.writeError(w, r, http.StatusForbidden,
			"You are not authorized to perform the requested action: "+action+".")
	case errors.As(err, &notFound):
		h.writeError(w, r, http.StatusNotFound, notFound.Error())
	case errors.As(err, &invalid):
		h.writeError(w, r, http.StatusBadRequest, invalid.Error())
	case errors.As(err, &conflict):
		h.writeError(w, r, http.StatusConflict, conflict.Error())
	case errors.Is(err, appidentity.ErrNotImplemented):
		h.writeError(w, r, http.StatusNotImplemented, notImplementedMessage)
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
