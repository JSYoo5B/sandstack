package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// withoutArguments runs a controller that declares only what the path names.
func withoutArguments(operate operation) operation {
	return func(c call) error {
		if arguments := c.arguments(); arguments.err != nil {
			return arguments.err
		}
		return operate(c)
	}
}

// withoutQuery runs a controller that takes a body and whose schema leaves no
// room for a query.
func withoutQuery(operate operation) operation {
	return func(c call) error {
		for name := range webob.Query(c.request.URL.RawQuery) {
			return invalid("Schema error: Additional properties are not allowed (%s was unexpected)", app.Repr(name))
		}
		return operate(c)
	}
}

// withIdent refuses a path that names neither a UUID nor a logical name.
func (c call) withIdent(parameter string, operate operation) error {
	if ident := c.path[0]; !uuids.IsLike(ident) && !app.IsLogicalName(ident) {
		return invalid("Expected UUID or name for %s: %s", parameter, ident)
	}
	return operate(c)
}

// pageByName is a page whose marker does not have to be a UUID. One that no
// resource has is then not found.
func (a *arguments) pageByName() app.Page {
	marker := a.text("marker")
	delete(a.values, "marker")
	page := a.page()
	if marker != nil {
		page.Marker = *marker
	}
	return page
}

func (a *arguments) pageByNamedMarker() app.Page {
	if marker := a.text("marker"); marker != nil && !app.IsLogicalName(*marker) {
		a.refuse(invalid("Expected name for marker: %s", *marker))
	}
	return a.pageByName()
}

func (a *arguments) listedNode() string {
	node := a.text("node")
	if node == nil || *node == "" {
		return ""
	}
	if !uuids.IsLike(*node) && !app.IsLogicalName(*node) {
		a.refuse(invalid("Expected a logical name or UUID but received %s.", *node))
	}
	return *node
}

// replyList renders the views of a page, which hold every member.
func (c call) replyList(
	name, resource string, views []map[string]any, page app.Page, fields []string, extra ...pair,
) error {
	markers := make([]string, len(views))
	for i, view := range views {
		markers[i], _ = view["uuid"].(string)
		if err := checkKnown(view, fields); err != nil {
			return err
		}
		views[i] = pick(view, fields)
	}
	return c.collection(name, resource, views, markers, page, fields, extra...)
}

func (c call) replyFields(view map[string]any, fields []string) error {
	if err := checkKnown(view, fields); err != nil {
		return err
	}
	return c.reply(http.StatusOK, pick(view, fields))
}

// tooOld refuses a resource that is newer than the microversion. Ironic hides
// it from readers only.
func (c call) tooOld(message string) error {
	if c.request.Method == http.MethodGet || c.request.Method == http.MethodHead {
		return notFound(message)
	}
	return fault{status: http.StatusMethodNotAllowed, detail: message}
}
