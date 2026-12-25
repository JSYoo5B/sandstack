package baremetal

import "net/http"

// routeIndicators follows Ironic's IndicatorController, which no microversion
// hides.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py
func (c call) routeIndicators(rest []string) error {
	set := func(c call) error {
		return c.empty(http.StatusNoContent, c.service.SetIndicatorState(c.caller, c.path[0], rest[0]))
	}
	switch len(rest) {
	case 0:
		return c.choose(methods{"GET": call.listIndicators, "PUT": func(call) error {
			return invalid("Missing mandatory parameter: indicator")
		}})
	case 1:
		return c.choose(methods{
			"GET": withoutArguments(func(c call) error {
				state, err := c.service.IndicatorState(c.caller, c.path[0], rest[0])
				if err != nil {
					return err
				}
				return c.reply(http.StatusOK, map[string]any{"state": state})
			}),
			"PUT": func(c call) error {
				arguments := c.arguments("state")
				arguments.require("state")
				arguments.text("state")
				if arguments.err != nil {
					return arguments.err
				}
				return set(c)
			},
		})
	case 2:
		// Pecan passes the rest of the path as the state.
		if c.request.Method == http.MethodPut {
			return withoutArguments(set)(c)
		}
		return abort(http.StatusNotFound)
	default:
		return abort(http.StatusNotFound)
	}
}

func (c call) listIndicators() error {
	lights, err := c.service.Indicators(c.caller, c.path[0])
	if err != nil {
		return err
	}
	views := make([]map[string]any, len(lights))
	for i, light := range lights {
		name := light.Name + "@" + light.Component
		views[i] = map[string]any{
			"name": name, "component": light.Component, "readonly": light.ReadOnly, "states": light.States,
			"links": c.links("nodes", c.path[0]+"/management/indicators/"+name),
		}
	}
	return c.reply(http.StatusOK, map[string]any{"indicators": views})
}
