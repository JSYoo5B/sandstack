package image

import (
	"encoding/json"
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
	service      *app.Service
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	newRequestID func() string
}

// Register installs the supported Image operations on the root router.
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
	router.HandleFunc(CatalogPath, h.versions)
	router.HandleFunc(CatalogPath+"/", h.versions)
	router.HandleFunc(versionsPath, h.listVersions)
	router.Get(imageListPath, h.withProject(h.listImages))
	router.Post(imageListPath, h.withProject(h.createImage))
	router.Get(imageSchemaPath, h.withProject(rejectBody(showSchema(imageSchema))))
	router.Get(imageListSchemaPath, h.withProject(rejectBody(showSchema(imageListSchema))))
	router.Get(memberSchemaPath, h.withProject(rejectBody(showSchema(memberSchema))))
	router.Get(memberListSchemaPath, h.withProject(rejectBody(showSchema(memberListSchema))))
	router.Get(importInfoPath, h.withProject(rejectBody(h.showImportInfo)))
	router.Get(importDetailInfoPath, h.withProject(rejectBody(h.showImportDetailInfo)))
	router.Get(storesInfoPath, h.withProject(rejectBody(showStoresInfo)))
	router.Get(storesDetailInfoPath, h.withProject(rejectBody(showStoresInfo)))
	router.Get(usageInfoPath, h.withProject(showUsageInfo))
	registerImageCache(router, h)
	registerGoneTasks(router, h)
	registerMetadefNamespaces(router, h)
	resource := Path + "/images/{imageID}"
	router.Get(resource, h.withProject(rejectBody(h.showImage)))
	router.Patch(resource, h.withProject(h.updateImage))
	router.Delete(resource, h.withProject(rejectBody(h.deleteImage)))
	router.Get(resource+"/file", h.withProject(rejectBody(h.downloadImage)))
	router.Put(resource+"/file", h.withProject(h.uploadImage))
	router.Put(resource+"/stage", h.withProject(h.stageImage))
	router.Post(resource+"/import", h.withProject(h.importImage))
	router.Get(resource+"/tasks", h.withProject(rejectBody(h.listImageTasks)))
	router.Get(resource+"/locations", h.withProject(h.listLocations))
	router.Post(resource+"/actions/deactivate", h.withProject(h.deactivateImage))
	router.Post(resource+"/actions/reactivate", h.withProject(h.reactivateImage))
	router.Put(resource+"/tags/{tag}", h.withProject(rejectBody(h.addTag)))
	router.Delete(resource+"/tags/{tag}", h.withProject(rejectBody(h.removeTag)))
	router.Get(resource+"/members", h.withProject(rejectBody(h.listMembers)))
	router.Post(resource+"/members", h.withProject(h.addMember))
	member := resource + "/members/{memberID}"
	router.Get(member, h.withProject(rejectBody(h.showMember)))
	router.Put(member, h.withProject(h.updateMember))
	router.Delete(member, h.withProject(rejectBody(h.removeMember)))
	router.Delete(Path+"/stores/{storeID}/{imageID}", h.withProject(rejectBody(showNotFound)))
	router.Get(Path+"/stores/{storeID}/{imageID}/tempurl", h.withProject(rejectBody(showNotFound)))
	registerRejectedMethods(router, h)
}

func (h handler) withProject(next func(http.ResponseWriter, *http.Request, app.Caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w, r)
			return
		}
		context, err := h.tokenContext(tokens[0])
		if err != nil {
			writeUnauthorized(w, r)
			return
		}
		if context.ProjectID == "" && context.DomainID == "" && !context.System {
			http.Error(w, "A project-scoped token is required.", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", responseRequestID(r, h.newRequestID))
		next(w, r, callerFor(context))
	}
}

func callerFor(context appidentity.TokenContext) app.Caller {
	caller := app.Caller{
		UserID:          context.UserID,
		UserDomainID:    context.UserDomainID,
		ProjectID:       context.ProjectID,
		ProjectDomainID: context.ProjectDomainID,
		DomainID:        context.DomainID,
		System:          context.System,
		Roles:           make([]string, 0, len(context.Roles)),
	}
	for _, role := range context.Roles {
		caller.Roles = append(caller.Roles, role.Name)
	}
	return caller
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
	WriteUnauthorized(w, r, "Keystone")
}

// WriteUnauthorized writes Glance's refusal of an unconfirmed identity.
func WriteUnauthorized(w http.ResponseWriter, r *http.Request, challenge string) {
	w.Header().Set("WWW-Authenticate", challenge)
	writeError(w, r, unauthorizedExplanation, http.StatusUnauthorized)
}
