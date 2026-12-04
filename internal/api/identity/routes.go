package identity

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const identityPath = "/identity/v3"

type handler struct {
	service     *appidentity.Service
	endpointURL func(*http.Request, string) string
	entries     []CatalogEntry
}

// Register installs the supported Identity v3 endpoints on the root router.
func Register(
	router chi.Router,
	service *appidentity.Service,
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
	additionalEntries ...CatalogEntry,
) {
	router = router.With(keystoneResponseHeaders(newRequestID))
	entries := append([]CatalogEntry{{
		ServiceID:  "f67f532d68cc4616bc5b81a6eb84ab7f",
		EndpointID: "9a077ab4b7f0463b95f1baccde36b964",
		Type:       "identity",
		Name:       "keystone",
		Path:       identityPath,
	}}, additionalEntries...)
	h := handler{service: service, endpointURL: endpointURL, entries: entries}
	authPath := identityPath + "/auth"
	router.Post(authPath+"/tokens", h.issueToken)
	router.Get(authPath+"/tokens", h.getToken)
	router.Head(authPath+"/tokens", h.getToken)
	router.Delete(authPath+"/tokens", h.revokeToken)
	router.Get(authPath+"/catalog", h.getCatalog)
	router.Head(authPath+"/catalog", h.getCatalog)
	router.Get(authPath+"/projects", h.listTokenProjects)
	router.Head(authPath+"/projects", h.listTokenProjects)
	router.Get(authPath+"/domains", h.listTokenDomains)
	router.Head(authPath+"/domains", h.listTokenDomains)
	router.Get(authPath+"/system", h.listTokenSystem)
	router.Head(authPath+"/system", h.listTokenSystem)
	projectPath := identityPath + "/projects/{projectID}"
	router.Get(projectPath, h.getProject)
	router.Head(projectPath, h.getProject)
	router.Get(projectPath+"/tags", h.listProjectTags)
	router.Head(projectPath+"/tags", h.listProjectTags)
	domainPath := identityPath + "/domains/{domainID}"
	router.Get(domainPath, h.getDomain)
	router.Head(domainPath, h.getDomain)
	userPath := identityPath + "/users/{userID}"
	router.Get(userPath, h.getUser)
	router.Head(userPath, h.getUser)
	router.Post(userPath+"/password", h.changePassword)
	router.Get(userPath+"/groups", h.listUserGroups)
	router.Head(userPath+"/groups", h.listUserGroups)
	userProjectsPath := userPath + "/projects"
	router.Get(userProjectsPath, h.listUserProjects)
	router.Head(userProjectsPath, h.listUserProjects)
	credentialsPath := identityPath + "/users/{userID}/application_credentials"
	router.Post(credentialsPath, h.createApplicationCredential)
	router.Get(credentialsPath, h.listApplicationCredentials)
	router.Head(credentialsPath, h.listApplicationCredentials)
	router.Get(credentialsPath+"/{credentialID}", h.getApplicationCredential)
	router.Head(credentialsPath+"/{credentialID}", h.getApplicationCredential)
	router.Delete(credentialsPath+"/{credentialID}", h.deleteApplicationCredential)
	ec2Path := userPath + "/credentials/OS-EC2"
	router.Post(ec2Path, h.createEC2Credential)
	router.Get(ec2Path, h.listEC2Credentials)
	router.Head(ec2Path, h.listEC2Credentials)
	router.Get(ec2Path+"/{credentialID}", h.getEC2Credential)
	router.Head(ec2Path+"/{credentialID}", h.getEC2Credential)
	router.Delete(ec2Path+"/{credentialID}", h.deleteEC2Credential)
	credentialPath := identityPath + "/credentials"
	router.Get(credentialPath, h.listCredentials)
	router.Head(credentialPath, h.listCredentials)
	router.Get(credentialPath+"/{credentialID}", h.getCredential)
	router.Head(credentialPath+"/{credentialID}", h.getCredential)
	router.Delete(credentialPath+"/{credentialID}", h.deleteCredential)
	regionPath := identityPath + "/regions"
	router.Get(regionPath, h.listRegions)
	router.Head(regionPath, h.listRegions)
	router.Get(regionPath+"/{regionID}", h.getRegion)
	router.Head(regionPath+"/{regionID}", h.getRegion)
	router.Get(identityPath+"/roles/{roleID}", h.getRole)
	router.Head(identityPath+"/roles/{roleID}", h.getRole)
	for _, operation := range administrativeOperations {
		router.Method(operation.method, identityPath+operation.path, h.refuseAdministration(operation.action))
		if operation.method == http.MethodGet {
			router.Method(http.MethodHead, identityPath+operation.path, h.refuseAdministration(operation.action))
		}
	}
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

const unauthorizedMessage = "The request you have made requires authentication."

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

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		// The response has already started, so a write failure cannot be retried.
		_ = json.NewEncoder(w).Encode(body)
	}
}
