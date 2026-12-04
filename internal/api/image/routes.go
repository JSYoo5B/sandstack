package image

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	// CatalogPath is the base URL to which Gophercloud adds its API version.
	CatalogPath = "/image"
	// Path is the base path of the Image v2 routes.
	Path = CatalogPath + "/v2"
)

type handler struct {
	service         *app.Service
	projectForToken func(string) (string, error)
	userForToken    func(string) (string, error)
	endpointURL     func(*http.Request, string) string
	newRequestID    func() string
}

// Register installs the supported Image operations on the root router.
func Register(
	router chi.Router,
	service *app.Service,
	projectForToken func(string) (string, error),
	userForToken func(string) (string, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) {
	h := handler{
		service: service, projectForToken: projectForToken, userForToken: userForToken,
		endpointURL: endpointURL, newRequestID: newRequestID,
	}
	router.Get(CatalogPath, h.versions)
	router.Get(CatalogPath+"/", h.versions)
	router.Get(imageListPath, h.withProject(h.listImages))
	router.Post(imageListPath, h.withProject(h.createImage))
	router.Get(imageSchemaPath, h.withProject(showSchema(imageSchema)))
	router.Get(imageListSchemaPath, h.withProject(showSchema(imageListSchema)))
	router.Get(memberSchemaPath, h.withProject(showSchema(memberSchema)))
	router.Get(memberListSchemaPath, h.withProject(showSchema(memberListSchema)))
	router.Get(importInfoPath, h.withProject(h.showImportInfo))
	registerGoneTasks(router, h)
	resource := Path + "/images/{imageID}"
	router.Get(resource, h.withProject(h.showImage))
	router.Patch(resource, h.withProject(h.updateImage))
	router.Delete(resource, h.withProject(h.deleteImage))
	router.Get(resource+"/file", h.withProject(h.downloadImage))
	router.Put(resource+"/file", h.withProject(h.uploadImage))
	router.Put(resource+"/stage", h.withProject(h.stageImage))
	router.Post(resource+"/import", h.withProject(h.importImage))
	router.Get(resource+"/tasks", h.withProject(rejectBody(h.listImageTasks)))
	router.Post(resource+"/actions/deactivate", h.withProject(h.deactivateImage))
	router.Post(resource+"/actions/reactivate", h.withProject(h.reactivateImage))
	router.Put(resource+"/tags/{tag}", h.withProject(h.addTag))
	router.Delete(resource+"/tags/{tag}", h.withProject(h.removeTag))
	router.Get(resource+"/members", h.withProject(h.listMembers))
	router.Post(resource+"/members", h.withProject(h.addMember))
	member := resource + "/members/{memberID}"
	router.Get(member, h.withProject(h.showMember))
	router.Put(member, h.withProject(h.updateMember))
	router.Delete(member, h.withProject(h.removeMember))
}

func (h handler) withProject(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w, r)
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		if errors.Is(err, appidentity.ErrProjectScopeRequired) {
			http.Error(w, "A project-scoped token is required.", http.StatusForbidden)
			return
		}
		if err != nil || projectID == "" {
			writeUnauthorized(w, r)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", h.newRequestID())
		next(w, r, projectID)
	}
}

type versionInfo struct {
	ID     string        `json:"id"`
	Status string        `json:"status"`
	Links  []versionLink `json:"links"`
}

type versionLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

func (h handler) versions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusMultipleChoices, struct {
		Versions []versionInfo `json:"versions"`
	}{Versions: []versionInfo{{
		ID:     "v2.0",
		Status: "CURRENT",
		Links:  []versionLink{{Rel: "self", Href: h.endpointURL(r, Path+"/")}},
	}}})
}

func apiLink(path string) string {
	return strings.TrimPrefix(path, CatalogPath)
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func writeUnauthorized(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", "Keystone")
	writeError(w, r, unauthorizedExplanation, http.StatusUnauthorized)
}
