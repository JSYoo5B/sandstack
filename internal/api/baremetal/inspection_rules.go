package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

var ruleDefaults = []string{"uuid", "priority", "phase", "description"}

// routeInspectionRules follows Ironic's InspectionRuleController.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/inspection_rule.py
func (c call) routeInspectionRules() error {
	if len(c.path) > 1 {
		return abort(http.StatusNotFound)
	}
	supported := func(operate operation) operation {
		return func(c call) error {
			if c.caller.Minor < 96 {
				return c.tooOld("The API version does not allow inspection rules")
			}
			return operate(c)
		}
	}
	if len(c.path) == 0 {
		missing := supported(func(call) error { return invalid("Missing mandatory parameter: inspection_rule_uuid") })
		return c.choose(methods{
			"GET": supported(call.listRules), "POST": supported(withoutQuery(call.createRule)),
			"PATCH": missing, "DELETE": missing,
		})
	}
	return c.choose(methods{
		"GET": supported(call.showRule), "PATCH": supported(call.updateRule),
		"DELETE": supported(withoutArguments(func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteInspectionRule(c.caller, c.path[0]))
		})),
	})
}

// renderRule links to "inspection", as Ironic does, where nothing is served.
func (c call) renderRule(rule domain.InspectionRule) map[string]any {
	view := app.InspectionRuleAttributes(rule)
	delete(view, "id")
	view["links"] = c.links("inspection", rule.UUID)
	return view
}

// listRules accepts a phase, which Ironic puts into the next link without
// filtering by it.
func (c call) listRules() error {
	arguments := c.arguments(append([]string{"fields", "detail", "phase"}, pageArguments...)...)
	page, fields := arguments.pageByName(), arguments.list("fields")
	detail, phase := arguments.boolean("detail"), arguments.text("phase")
	if arguments.err != nil {
		return arguments.err
	}
	rules, err := c.service.InspectionRules(c.caller, page)
	if err != nil {
		return err
	}
	if fields, err = c.returnFields(fields, detail, ruleDefaults); err != nil {
		return err
	}
	views := make([]map[string]any, len(rules))
	for i, rule := range rules {
		views[i] = c.renderRule(rule)
	}
	filters := map[string]any{}
	if phase != nil && *phase != "" {
		filters["phase"] = *phase
	}
	extra := append([]pair{{"filters", app.Repr(filters)}}, flags(map[string]*bool{"detail": detail})...)
	return c.replyList("inspection_rules", "inspection", views, page, fields, extra...)
}

func (c call) createRule() error {
	body, err := c.object("inspection_rule")
	if err != nil {
		return err
	}
	rule, err := c.service.CreateInspectionRule(c.caller, body)
	if err != nil {
		return err
	}
	return c.created("inspection_rules", rule.UUID, c.renderRule(rule))
}

func (c call) showRule() error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	rule, err := c.service.InspectionRule(c.caller, c.path[0])
	if err != nil {
		return err
	}
	return c.replyFields(c.renderRule(rule), fields)
}

func (c call) updateRule() error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	rule, err := c.service.UpdateInspectionRule(c.caller, c.path[0], patch)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderRule(rule))
}
