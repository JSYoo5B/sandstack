package dns

import (
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// exception is an answer that Pecan writes itself instead of leaving it to
// Designate's fault wrapper.
//
// https://github.com/openstack/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py
type exception struct {
	status        int
	message, html string
}

func (e exception) Error() string { return http.StatusText(e.status) }

func (e exception) write(w http.ResponseWriter, r *http.Request) {
	accept := r.Header.Get("Accept")
	if webob.Accepts(accept, "application/json") &&
		!webob.Accepts(accept, "text/plain") && !webob.Accepts(accept, "text/html") {
		writeJSON(w, e.status, struct {
			Code        int     `json:"code"`
			Title       string  `json:"title"`
			Description *string `json:"description"`
		}{Code: e.status, Title: http.StatusText(e.status)})
		return
	}
	webob.WriteBody(w, r, e.status, e.message, e.html)
}

func movedTo(location string) exception {
	body := func(location string) string {
		return `The resource has been moved to <a href="` + location + `">` + location + "</a>;\n" +
			"you should be redirected automatically.\n\n"
	}
	return exception{
		status: http.StatusMovedPermanently, message: body(location), html: body(webob.EscapeHTML(location)),
	}
}

func notAcceptable(accept string) exception {
	body := func(accept string) string {
		return "The resource could not be generated that was acceptable to your browser\n" +
			"(content of type " + accept + ". <br /><br />\n"
	}
	return exception{
		status: http.StatusNotAcceptable, message: body(accept), html: body(webob.EscapeHTML(accept)),
	}
}

// bodyTooLarge answers a body over the limit that declares no length. The
// sizelimit filter refuses the others ahead of authentication.
func bodyTooLarge() exception {
	const message = "Request is too large. Larger than 114688.<br /><br />\n\n\n"
	return exception{status: http.StatusRequestEntityTooLarge, message: message, html: message}
}
