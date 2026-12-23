package image

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	cachePath        = Path + "/cache"
	cachedImagePath  = cachePath + "/{imageID}"
	cachedNodesPath  = cachePath + "/nodes/{imageID}"
	cacheUnsupported = "Caching via API is not supported at this site."
)

// registerImageCache serves the cache API as Glance does without an image cache
// directory. Its {image_id} route also takes /cache/clean and /cache/prune.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/cached_images.py#L77-L251
func registerImageCache(router chi.Router, h handler) {
	router.Get(cachePath, h.withProject(rejectBody(h.refuseCache("cache_list"))))
	router.Delete(cachePath, h.withProject(h.refuseCache("cache_delete")))
	router.Put(cachedImagePath, h.withProject(h.queueCachedImage))
	router.Delete(cachedImagePath, h.withProject(h.deleteCachedImage))
	router.Get(cachedNodesPath, h.withProject(rejectBody(h.refuseCache("list_cached_nodes"))))
}

func (h handler) refuseCache(rule string) func(http.ResponseWriter, *http.Request, app.Caller) {
	return func(w http.ResponseWriter, r *http.Request, caller app.Caller) {
		writeCacheRefusal(w, r, h.service.AuthorizeCache(caller, rule))
	}
}

func (h handler) queueCachedImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	err := h.service.AuthorizeCacheImage(caller, "cache_image", imageID)
	if errors.Is(err, app.ErrImageNotFound) {
		writeError(w, r, "Image "+imageID+" not found.", http.StatusNotFound)
		return
	}
	writeCacheRefusal(w, r, err)
}

// deleteCachedImage answers a missing image with 500, as Glance does when it
// looks for one in the cache it does not have.
func (h handler) deleteCachedImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	err := h.service.AuthorizeCacheImage(caller, "cache_delete", pathParam(r, "imageID"))
	if errors.Is(err, app.ErrImageNotFound) {
		writeError(w, r, errImageServer.Error(), http.StatusInternalServerError)
		return
	}
	writeCacheRefusal(w, r, err)
}

func writeCacheRefusal(w http.ResponseWriter, r *http.Request, err error) {
	var forbidden *app.ForbiddenError
	if errors.As(err, &forbidden) {
		writeError(w, r, accessDenied, http.StatusForbidden)
		return
	}
	writeError(w, r, cacheUnsupported, http.StatusNotFound)
}
