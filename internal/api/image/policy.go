package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const resourceNotFound = "The resource could not be found."

func writePolicyError(w http.ResponseWriter, r *http.Request, err error) bool {
	var forbidden *app.ForbiddenError
	switch {
	case errors.As(err, &forbidden):
		writeError(w, r, forbidden.Error(), http.StatusForbidden)
	case errors.Is(err, app.ErrImageConcealed):
		writeError(w, r, resourceNotFound, http.StatusNotFound)
	default:
		return false
	}
	return true
}
