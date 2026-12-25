package loadbalancer

import (
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// declaredArguments returns the query arguments that WSME accepts for a route,
// or false for the lists and views whose controllers ignore others.
// https://opendev.org/x/wsme/src/commit/112aa3033dc41bd53e4dac14187ecb12c318a964/wsme/rest/args.py
func declaredArguments(method, path string) ([]string, bool) {
	segments := strings.FieldsFunc(path, func(character rune) bool { return character == '/' })
	if len(segments) > 2 && (segments[2] == "members" || segments[2] == "rules") {
		segments = segments[2:]
	}
	if len(segments) == 0 {
		return []string{}, true
	}
	name := segments[0]
	collection := refusedCollections[name]
	switch {
	case method == http.MethodGet:
		return declaredViewArguments(name, segments)
	case method == http.MethodPost, len(segments) == 3 && segments[2] == "failover":
		return []string{}, true
	case method == http.MethodPut && len(segments) == 1:
		return []string{"additive_only"}, true
	case method == http.MethodDelete && name == "loadbalancers":
		return []string{collection.id, "cascade"}, true
	case method == http.MethodDelete && collection.deleted != "":
		return []string{collection.deleted}, true
	default:
		return []string{collection.id}, true
	}
}

func declaredViewArguments(name string, segments []string) ([]string, bool) {
	switch {
	case name == "quotas" && len(segments) == 2:
		return []string{refusedCollections[name].id}, true
	case name != "providers" && len(segments) == 3 && isView(name, segments[2]):
		return []string{}, true
	default:
		return nil, false
	}
}

func refuseUnknownArguments(r *http.Request, path string) error {
	declared, strict := declaredArguments(r.Method, path)
	if !strict {
		return nil
	}
	unknown := slices.DeleteFunc(webob.QueryNames(r.URL.RawQuery), func(name string) bool {
		return slices.Contains(declared, name)
	})
	if len(unknown) == 0 {
		return nil
	}
	// WSME lists them in the arbitrary order of a set.
	slices.Sort(unknown)
	return &clientError{message: `Unknown argument: "` + strings.Join(unknown, ", ") + `"`}
}

// narrowed serves a view with one more path segment. Pecan passes it as the
// fields to show, and WSME takes the text for a list of its characters.
func narrowed(show func(call) (any, error)) func(call) (any, error) {
	return func(c call) (any, error) {
		if c.page.fields == nil {
			c.page.fields = strings.Split(c.id("fields"), "")
		}
		return show(c)
	}
}

// emptyBody describes the request from the IDs in its path.
func emptyBody(r *http.Request, empty *emptyWrapper) app.EmptyBody {
	given := app.EmptyBody{Resource: empty.name, Null: empty.null, Update: r.Method == http.MethodPut}
	ids := []string{}
	for index, key := range chi.RouteContext(r.Context()).URLParams.Keys {
		if key != "*" {
			ids = append(ids, chi.RouteContext(r.Context()).URLParams.Values[index])
		}
	}
	switch {
	case len(ids) == 2:
		given.ParentID, given.ID = ids[0], ids[1]
	case len(ids) == 1 && slices.Contains([]string{"member", "members", "rule"}, empty.name):
		given.ParentID = ids[0]
	case len(ids) == 1:
		given.ID = ids[0]
	}
	return given
}
