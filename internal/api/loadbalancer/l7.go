package loadbalancer

import "github.com/JSYoo5B/sandstack/internal/platform/webob"

func (h handler) listL7Policies(c call) (any, error) {
	found, err := h.service.ListL7Policies(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	return h.list(c, l7Policies, "l7policies", bodies(found, l7PolicyBody))
}

func (h handler) createL7Policy(c call) (any, error) {
	given, err := readObject(c.Request, "l7policy_", "l7policy", l7PolicyCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateL7Policy(c.caller, l7PolicyCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"l7policy": l7PolicyBody(created)}, nil
}

func (h handler) getL7Policy(c call) (any, error) {
	found, err := h.service.GetL7Policy(c.caller, c.id("l7PolicyID"))
	if err != nil {
		return nil, err
	}
	return show(c, "l7policy", l7PolicyBody(found)), nil
}

func (h handler) updateL7Policy(c call) (any, error) {
	given, err := readUpdate(c.Request, "l7policy_", "l7policy", l7PolicyUpdate, func() error {
		_, err := h.service.GetL7Policy(c.caller, c.id("l7PolicyID"))
		return err
	})
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateL7Policy(c.caller, c.id("l7PolicyID"), l7PolicyUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"l7policy": l7PolicyBody(updated)}, nil
}

func (h handler) deleteL7Policy(c call) (any, error) {
	return nil, h.service.DeleteL7Policy(c.caller, c.id("l7PolicyID"))
}

func (h handler) listL7Rules(c call) (any, error) {
	found, err := h.service.ListL7Rules(c.caller, c.id("l7PolicyID"))
	if err != nil {
		return nil, err
	}
	return h.list(c, l7Rules, "rules", bodies(found, l7RuleBody))
}

func (h handler) createL7Rule(c call) (any, error) {
	given, err := readObject(c.Request, "rule_", "rule", l7RuleCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateL7Rule(c.caller, c.id("l7PolicyID"), l7RuleCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"rule": l7RuleBody(created)}, nil
}

func (h handler) getL7Rule(c call) (any, error) {
	found, err := h.service.GetL7Rule(c.caller, c.id("l7PolicyID"), c.id("l7RuleID"))
	if err != nil {
		return nil, err
	}
	return show(c, "rule", l7RuleBody(found)), nil
}

func (h handler) updateL7Rule(c call) (any, error) {
	given, err := readUpdate(c.Request, "l7rule_", "rule", l7RuleUpdate, func() error {
		_, err := h.service.GetL7Rule(c.caller, c.id("l7PolicyID"), c.id("l7RuleID"))
		return err
	})
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateL7Rule(
		c.caller, c.id("l7PolicyID"), c.id("l7RuleID"), l7RuleUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"rule": l7RuleBody(updated)}, nil
}

func (h handler) deleteL7Rule(c call) (any, error) {
	return nil, h.service.DeleteL7Rule(c.caller, c.id("l7PolicyID"), c.id("l7RuleID"))
}
