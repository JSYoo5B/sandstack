package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

var (
	templateMembers = []string{
		"created_at", "description", "extra", "links", "name", "steps", "updated_at", "uuid",
	}
	// stepResourceDefaults are the members of a list of templates or runbooks.
	stepResourceDefaults = []string{"uuid", "name"}
)

// routeDeployTemplates follows Ironic's DeployTemplatesController.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/deploy_template.py
func (c call) routeDeployTemplates() error {
	if len(c.path) > 1 {
		return abort(http.StatusNotFound)
	}
	supported := func(operate operation) operation {
		return func(c call) error {
			if c.caller.Minor < 55 {
				return c.tooOld("The API version does not allow deploy templates")
			}
			return operate(c)
		}
	}
	if len(c.path) == 0 {
		missing := supported(func(call) error { return invalid("Missing mandatory parameter: template_ident") })
		return c.choose(methods{
			"GET": supported(call.listTemplates), "POST": supported(call.createTemplate),
			"PATCH": missing, "DELETE": missing,
		})
	}
	identified := func(operate operation) operation {
		return supported(func(c call) error { return c.withIdent("template_ident", operate) })
	}
	return c.choose(methods{
		"GET": identified(call.showTemplate), "PATCH": identified(call.updateTemplate),
		"DELETE": identified(withoutArguments(func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteDeployTemplate(c.caller, c.path[0]))
		})),
	})
}

func (c call) renderTemplate(template domain.DeployTemplate) map[string]any {
	view := app.DeployTemplateAttributes(template)
	delete(view, "id")
	view["links"] = c.links("deploy_templates", template.UUID)
	return view
}

func (c call) listTemplates() error {
	arguments := c.arguments(append([]string{"fields", "detail"}, pageArguments...)...)
	page, fields, detail := arguments.pageByNamedMarker(), arguments.list("fields"), arguments.boolean("detail")
	if arguments.err != nil {
		return arguments.err
	}
	if err := checkListed(fields, templateMembers); err != nil {
		return err
	}
	templates, err := c.service.DeployTemplates(c.caller, page)
	if err != nil {
		return err
	}
	if fields, err = c.returnFields(fields, detail, stepResourceDefaults); err != nil {
		return err
	}
	views := make([]map[string]any, len(templates))
	for i, template := range templates {
		views[i] = c.renderTemplate(template)
	}
	return c.replyList("deploy_templates", "deploy_templates", views, page, fields,
		flags(map[string]*bool{"detail": detail})...)
}

func (c call) createTemplate() error {
	body, err := c.object("template")
	if err != nil {
		return err
	}
	template, err := c.service.CreateDeployTemplate(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("deploy_templates", template.UUID, c.renderTemplate(template))
}

func (c call) showTemplate() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	if err := checkListed(fields, templateMembers); err != nil {
		return err
	}
	template, err := c.service.DeployTemplate(c.caller, c.path[0])
	if err != nil {
		return err
	}
	return c.replyFields(c.renderTemplate(template), fields)
}

func (c call) updateTemplate() error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	template, err := c.service.UpdateDeployTemplate(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderTemplate(template))
}
