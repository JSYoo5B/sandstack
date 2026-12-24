package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
)

func registerImageImportControls(router chi.Router, service *appimage.Service) {
	hold := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldImports(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/image/hold-imports", hold)
	router.Delete("/image/hold-imports", hold)

	const imagePath = "/image/images/{resourceID}"
	finish := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := service.FinishImport(controlPathParam(r, "resourceID"), failed)
			switch {
			case errors.Is(err, appimage.ErrImageNotFound):
				http.Error(w, "Image not found", http.StatusNotFound)
			case errors.Is(err, appimage.ErrImportNotPending):
				http.Error(w, "Image has no pending import", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the image import", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put(imagePath+"/complete-import", finish(false))
	router.Put(imagePath+"/fail-import", finish(true))
}
