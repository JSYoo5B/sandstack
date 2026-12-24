package image

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	noContentType = "text/html; charset=UTF-8"

	methodNotImplemented = "The server has either erred or is incapable of performing the requested operation."

	unauthorizedExplanation = "This server could not verify that you are authorized to access the document " +
		"you requested. Either you supplied the wrong credentials (e.g., bad password), or your browser does " +
		"not understand how to supply the credentials required."
)

func writeError(w http.ResponseWriter, r *http.Request, explanation string, code int) {
	writeErrorDetail(w, r, explanation, "", code)
}

func writeErrorDetail(w http.ResponseWriter, r *http.Request, explanation, detail string, code int) {
	webob.Write(w, r, code, explanation, detail)
}

func writeStoredValueError(w http.ResponseWriter, r *http.Request, err error, prefix string) bool {
	var stored *app.StoredValueError
	if !errors.As(err, &stored) {
		return false
	}
	writeError(w, r, prefix+stored.Error(), http.StatusBadRequest)
	return true
}

func writeUnsupportedMedia(w http.ResponseWriter, r *http.Request, mediaType, detail string) {
	const prefix, middle = "The request media type ", " is not supported by this server.\n<br /><br />\n"
	webob.WriteBody(w, r, http.StatusUnsupportedMediaType, prefix+mediaType+middle+detail,
		prefix+webob.EscapeHTML(mediaType)+middle+webob.EscapeHTML(detail))
}

func writeNoContent(w http.ResponseWriter) {
	w.Header().Set("Content-Type", noContentType)
	w.WriteHeader(http.StatusNoContent)
}
