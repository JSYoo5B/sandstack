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
	projectPath := identityPath + "/projects/{projectID}"
	router.Get(projectPath, h.getProject)
	router.Head(projectPath, h.getProject)
	domainPath := identityPath + "/domains/{domainID}"
	router.Get(domainPath, h.getDomain)
	router.Head(domainPath, h.getDomain)
	userPath := identityPath + "/users/{userID}"
	router.Get(userPath, h.getUser)
	router.Head(userPath, h.getUser)
	router.Post(userPath+"/password", h.changePassword)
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
	Code    int    `json:"code"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

func (h handler) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Keystone uri=\""+h.endpointURL(r, identityPath)+"\"")
	}
	writeJSON(w, r, status, errorResponse{Error: errorDetail{
		Code: status, Title: http.StatusText(status), Message: message,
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
