package volume

import (
	"net/http"
)

const resourceNotFoundMessage = "The resource could not be found."

func fromVersion(major, minor int, next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !versionAllows(w, r, major, minor) {
			return
		}
		next(w, r, projectID)
	}
}

func versionAllows(w http.ResponseWriter, r *http.Request, major, minor int) bool {
	if volumeVersion(r).AtLeast(major, minor) {
		return true
	}
	writeFault(w, http.StatusNotFound, "itemNotFound", resourceNotFoundMessage)
	return false
}
