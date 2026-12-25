package baremetal

import (
	"net/http"
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

// routeRunbooks follows Ironic's RunbooksController, whose router checks the
// microversion.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/runbook.py
func (c call) routeRunbooks() error {
	const unsupported = "The API version does not allow runbooks"
	switch {
	case c.caller.Minor >= 92:
	case c.request.Method == http.MethodGet:
		return abort(http.StatusNotFound, unsupported)
	default:
		return abort(http.StatusMethodNotAllowed, unsupported)
	}
	if len(c.path) == 0 {
		missing := func(call) error { return invalid("Missing mandatory parameter: runbook_ident") }
		return c.choose(methods{
			"GET": call.listRunbooks, "POST": withoutQuery(call.createRunbook), "PATCH": missing, "DELETE": missing,
		})
	}
	if len(c.path) > 1 {
		return c.routeRunbookTraits(c.path[1:])
	}
	identified := func(operate operation) operation {
		return func(c call) error { return c.withIdent("runbook_ident", operate) }
	}
	return c.choose(methods{
		"GET": identified(call.showRunbook), "PATCH": identified(call.updateRunbook),
		"DELETE": identified(withoutArguments(func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteRunbook(c.caller, c.path[0]))
		})),
	})
}

func (c call) routeRunbookTraits(rest []string) error {
	switch {
	case rest[0] != "traits":
		return abort(http.StatusNotFound)
	case !app.ShowsRunbookTraits(c.caller.Minor):
		return abort(http.StatusNotFound, "The API version does not allow runbook traits")
	case len(rest) > 2:
		return abort(http.StatusNotFound)
	}
	trait := ""
	if len(rest) == 2 {
		trait = rest[1]
	}
	operations := methods{
		"PUT": func(c call) error { return c.putRunbookTraits(trait) },
		"DELETE": withoutArguments(func(c call) error {
			return c.empty(http.StatusNoContent, c.service.RemoveRunbookTrait(c.caller, c.path[0], trait))
		}),
	}
	if trait == "" {
		operations["GET"] = withoutArguments(func(c call) error {
			traits, err := c.service.RunbookTraits(c.caller, c.path[0])
			if err != nil {
				return err
			}
			return c.reply(http.StatusOK, map[string]any{"traits": traits})
		})
	}
	return c.choose(operations)
}

func (c call) putRunbookTraits(trait string) error {
	body, err := c.document()
	if err != nil {
		return err
	}
	if err := c.service.PutRunbookTraits(c.caller, c.path[0], trait, body); err != nil {
		return err
	}
	if trait != "" {
		c.Header().Set("Location", c.url()+"/v1/runbooks/"+url.PathEscape(c.path[0])+"/traits/"+trait)
	}
	return c.empty(http.StatusNoContent, nil)
}

func (c call) renderRunbook(runbook domain.Runbook) map[string]any {
	view := app.RunbookAttributes(runbook)
	delete(view, "id")
	if !app.ShowsRunbookTraits(c.caller.Minor) {
		delete(view, "traits")
		delete(view, "description")
	}
	view["links"] = c.links("runbooks", runbook.UUID)
	return view
}

func (c call) listRunbooks() error {
	arguments := c.arguments(append([]string{"fields", "detail", "project"}, pageArguments...)...)
	page, fields := arguments.pageByNamedMarker(), arguments.list("fields")
	detail, project := arguments.boolean("detail"), arguments.boolean("project")
	if arguments.err != nil {
		return arguments.err
	}
	runbooks, err := c.service.Runbooks(c.caller, project != nil && *project, page)
	if err != nil {
		return err
	}
	if fields, err = c.returnFields(fields, detail, stepResourceDefaults); err != nil {
		return err
	}
	views := make([]map[string]any, len(runbooks))
	for i, runbook := range runbooks {
		views[i] = c.renderRunbook(runbook)
	}
	return c.replyList("runbooks", "runbooks", views, page, fields, flags(map[string]*bool{"detail": detail})...)
}

func (c call) createRunbook() error {
	body, err := c.object("runbook")
	if err != nil {
		return err
	}
	runbook, err := c.service.CreateRunbook(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("runbooks", runbook.UUID, c.renderRunbook(runbook))
}

func (c call) showRunbook() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	runbook, err := c.service.Runbook(c.caller, c.path[0])
	if err != nil {
		return err
	}
	return c.replyFields(c.renderRunbook(runbook), fields)
}

func (c call) updateRunbook() error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	runbook, err := c.service.UpdateRunbook(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderRunbook(runbook))
}
