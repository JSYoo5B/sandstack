package loadbalancer

import (
	"errors"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

var (
	balancers = newCollection(balancerBody(app.LoadBalancerView{}), nil)
	listeners = newCollection(listenerBody(app.ListenerView{}), parentBalancer)
	pools     = newCollection(poolBody(app.PoolView{}), func(item body) body {
		hidden := parentBalancer(item)
		hidden["healthmonitor_id"] = item["healthmonitor_id"]
		return hidden
	})
	members  = newCollection(memberBody(domain.Member{}), nil)
	monitors = newCollection(monitorBody(domain.HealthMonitor{}), func(item body) body {
		return body{"pool_id": item["pools"].([]body)[0]["id"]}
	})
	l7Policies = newCollection(l7PolicyBody(app.L7PolicyView{}), nil)
	l7Rules    = newCollection(l7RuleBody(domain.L7Rule{}), nil)
	quotas     = untagged(quotaBody(app.ProjectQuota{}))
)

func parentBalancer(item body) body {
	id := item["loadbalancers"].([]body)[0]["id"]
	return body{"loadbalancer_id": id, "load_balancer_id": id}
}

// untagged describes resources that have no tags.
func untagged(empty body) collection {
	described := newCollection(empty, nil)
	described.fields = described.fields[1:]
	return described
}

func bodies[T any](items []T, render func(T) body) []body {
	rendered := []body{}
	for _, item := range items {
		rendered = append(rendered, render(item))
	}
	return rendered
}

func (h handler) listBalancers(c call) (any, error) {
	found, err := h.service.ListLoadBalancers(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	c = markedBy(c, h.service.MarkedLoadBalancer, balancerBody)
	return h.list(c, balancers, "loadbalancers", bodies(found, balancerBody))
}

func (h handler) createBalancer(c call) (any, error) {
	given, err := readObject(c.Request, "load_balancer", "loadbalancer", balancerCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateLoadBalancer(c.caller, balancerCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"loadbalancer": fullBalancerBody(created)}, nil
}

func (h handler) getBalancer(c call) (any, error) {
	found, err := h.service.GetLoadBalancer(c.caller, c.id("balancerID"))
	if err != nil {
		return nil, err
	}
	return show(c, "loadbalancer", balancerBody(found)), nil
}

func (h handler) updateBalancer(c call) (any, error) {
	given, err := readObject(c.Request, "load_balancer", "loadbalancer", balancerUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateLoadBalancer(c.caller, c.id("balancerID"), app.LoadBalancerUpdate{
		SettingsUpdate:   settingsUpdate(given),
		QoSPolicyID:      changed(given, "vip_qos_policy_id", ""),
		SecurityGroupIDs: given.changedTexts("vip_sg_ids", []string{}),
	})
	if err != nil {
		return nil, err
	}
	return body{"loadbalancer": balancerBody(updated)}, nil
}

func (h handler) deleteBalancer(c call) (any, error) {
	cascade := boolFromString(webob.Query(c.URL.RawQuery).Get("cascade"))
	return nil, h.service.DeleteLoadBalancer(c.caller, c.id("balancerID"), cascade)
}

// deleteBalancerByPath serves a path with one more segment, which Pecan passes
// as the cascade argument. A cascade in the query replaces it.
func (h handler) deleteBalancerByPath(c call) (any, error) {
	switch name := c.id("cascade"); {
	case isView("loadbalancers", name):
		return nil, errViewOnly
	case name == "failover":
		return nil, missingArgument("id")
	case webob.Query(c.URL.RawQuery).Has("cascade"):
		return h.deleteBalancer(c)
	default:
		return nil, h.service.DeleteLoadBalancer(c.caller, c.id("balancerID"), boolFromString(name))
	}
}

func (h handler) balancerStatus(c call) (any, error) {
	found, err := h.service.LoadBalancerStatus(c.caller, c.id("balancerID"))
	if err != nil {
		return nil, err
	}
	return body{"statuses": statusTree(found)}, nil
}

func (h handler) balancerStats(c call) (any, error) {
	found, err := h.service.LoadBalancerStats(c.caller, c.id("balancerID"))
	if err != nil {
		return nil, err
	}
	return body{"stats": statsBody(found)}, nil
}

func (h handler) failoverBalancer(c call) (any, error) {
	return nil, h.service.FailoverLoadBalancer(c.caller, c.id("balancerID"))
}

func (h handler) listListeners(c call) (any, error) {
	found, err := h.service.ListListeners(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	c = markedBy(c, h.service.MarkedListener, listenerBody)
	return h.list(c, listeners, "listeners", bodies(found, listenerBody))
}

func (h handler) createListener(c call) (any, error) {
	given, err := readObject(c.Request, "listener_", "listener", listenerCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateListener(c.caller, listenerCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"listener": listenerBody(created)}, nil
}

func (h handler) getListener(c call) (any, error) {
	found, err := h.service.GetListener(c.caller, c.id("listenerID"))
	if err != nil {
		return nil, err
	}
	return show(c, "listener", listenerBody(found)), nil
}

func (h handler) updateListener(c call) (any, error) {
	given, err := readObject(c.Request, "listener_", "listener", listenerUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateListener(c.caller, c.id("listenerID"), listenerUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"listener": listenerBody(updated)}, nil
}

func (h handler) deleteListener(c call) (any, error) {
	return nil, h.service.DeleteListener(c.caller, c.id("listenerID"))
}

func (h handler) listenerStats(c call) (any, error) {
	found, err := h.service.ListenerStats(c.caller, c.id("listenerID"))
	if err != nil {
		return nil, err
	}
	return body{"stats": statsBody(found)}, nil
}

func (h handler) listPools(c call) (any, error) {
	found, err := h.service.ListPools(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	c = markedBy(c, h.service.MarkedPool, poolBody)
	return h.list(c, pools, "pools", bodies(found, poolBody))
}

func (h handler) createPool(c call) (any, error) {
	given, err := readObject(c.Request, "pool_", "pool", poolCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreatePool(c.caller, poolCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"pool": poolBody(created)}, nil
}

func (h handler) getPool(c call) (any, error) {
	found, err := h.service.GetPool(c.caller, c.id("poolID"))
	if err != nil {
		return nil, err
	}
	return show(c, "pool", poolBody(found)), nil
}

func (h handler) updatePool(c call) (any, error) {
	given, err := readObject(c.Request, "pool_", "pool", poolUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdatePool(c.caller, c.id("poolID"), poolUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"pool": poolBody(updated)}, nil
}

func (h handler) deletePool(c call) (any, error) {
	return nil, h.service.DeletePool(c.caller, c.id("poolID"))
}

func (h handler) listMembers(c call) (any, error) {
	found, err := h.service.ListMembers(c.caller, c.id("poolID"))
	if err != nil {
		return nil, err
	}
	c = markedBy(c, h.service.MarkedMember, memberBody)
	return h.list(c, members.within("pool_id", c.id("poolID")), "members", bodies(found, memberBody))
}

func (h handler) createMember(c call) (any, error) {
	given, err := readObject(c.Request, "member_", "member", memberCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateMember(c.caller, c.id("poolID"), memberCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"member": memberBody(created)}, nil
}

func (h handler) replaceMembers(c call) (any, error) {
	entries, err := readBody(c.Request, "members_", "members", readMembers)
	if err != nil {
		var client *clientError
		if errors.As(err, &client) && client.message == missingArgument("members_").Error() {
			// The argument is optional to WSME, and the controller reads it anyway.
			return nil, &crash{message: "'NoneType' object has no attribute 'members'"}
		}
		return nil, err
	}
	requests := []app.MemberCreate{}
	for _, entry := range entries {
		requests = append(requests, memberCreateRequest(entry))
	}
	additive := boolFromString(webob.Query(c.URL.RawQuery).Get("additive_only"))
	return nil, h.service.ReplaceMembers(c.caller, c.id("poolID"), requests, additive)
}

func readMembers(value any, path string) ([]object, error) {
	given, _, err := listOf(nested(memberCreate))(value, path)
	if err != nil {
		return nil, err
	}
	return object{"members": given}.objects("members"), nil
}

func (h handler) getMember(c call) (any, error) {
	found, err := h.service.GetMember(c.caller, c.id("poolID"), c.id("memberID"))
	if err != nil {
		return nil, err
	}
	return show(c, "member", memberBody(found)), nil
}

func (h handler) updateMember(c call) (any, error) {
	given, err := readObject(c.Request, "member_", "member", memberUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateMember(
		c.caller, c.id("poolID"), c.id("memberID"), memberUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"member": memberBody(updated)}, nil
}

func (h handler) deleteMember(c call) (any, error) {
	return nil, h.service.DeleteMember(c.caller, c.id("poolID"), c.id("memberID"))
}

func (h handler) listMonitors(c call) (any, error) {
	found, err := h.service.ListMonitors(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	c = markedBy(c, h.service.MarkedMonitor, monitorBody)
	return h.list(c, monitors, "healthmonitors", bodies(found, monitorBody))
}

func (h handler) createMonitor(c call) (any, error) {
	given, err := readObject(c.Request, "health_monitor_", "healthmonitor", monitorCreate)
	if err != nil {
		return nil, err
	}
	created, err := h.service.CreateMonitor(c.caller, monitorCreateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"healthmonitor": monitorBody(created)}, nil
}

func (h handler) getMonitor(c call) (any, error) {
	found, err := h.service.GetMonitor(c.caller, c.id("monitorID"))
	if err != nil {
		return nil, err
	}
	return show(c, "healthmonitor", monitorBody(found)), nil
}

func (h handler) updateMonitor(c call) (any, error) {
	given, err := readObject(c.Request, "health_monitor_", "healthmonitor", monitorUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateMonitor(c.caller, c.id("monitorID"), monitorUpdateRequest(given))
	if err != nil {
		return nil, err
	}
	return body{"healthmonitor": monitorBody(updated)}, nil
}

func (h handler) deleteMonitor(c call) (any, error) {
	return nil, h.service.DeleteMonitor(c.caller, c.id("monitorID"))
}

func (h handler) listQuotas(c call) (any, error) {
	found, err := h.service.ListQuotas(c.caller, webob.Query(c.URL.RawQuery).Get("project_id"))
	if err != nil {
		return nil, err
	}
	return h.list(c, quotas, "quotas", bodies(found, quotaBody))
}

func (h handler) getQuota(c call) (any, error) {
	found, err := h.service.GetQuota(c.caller, c.id("projectID"))
	return body{"quota": quotaBody(found)}, err
}

func (h handler) defaultQuota(c call) (any, error) {
	found, err := h.service.DefaultQuota(c.caller, c.id("projectID"))
	return body{"quota": quotaBody(found)}, err
}

func (h handler) updateQuota(c call) (any, error) {
	given, err := readObject(c.Request, "quotas", "quota", quotaUpdate)
	if err != nil {
		return nil, err
	}
	updated, err := h.service.UpdateQuota(c.caller, c.id("projectID"), quotaUpdateRequest(given))
	return body{"quota": quotaBody(updated)}, err
}

func (h handler) deleteQuota(c call) (any, error) {
	return nil, h.service.DeleteQuota(c.caller, c.id("projectID"))
}
