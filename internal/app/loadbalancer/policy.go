package loadbalancer

import (
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const octaviaPolicySource = "https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/policies/"

const (
	contextIsAdminRule = "context_is_admin"
	actionPrefix       = "os_load-balancer_api:"
)

const (
	actionGetOne       = "get_one"
	actionGetAll       = "get_all"
	actionGetAllGlobal = "get_all-global"
	actionPost         = "post"
	actionPut          = "put"
	actionDelete       = "delete"
	actionFailover     = "put_failover"
	actionStats        = "get_stats"
	actionStatus       = "get_status"
	actionDefaults     = "get_defaults"
	securityGroupsPart = ":vip_sg_ids"
)

const (
	balancerPolicy = "loadbalancer:"
	listenerPolicy = "listener:"
	poolPolicy     = "pool:"
	memberPolicy   = "member:"
	monitorPolicy  = "healthmonitor:"
	l7PolicyPolicy = "l7policy:"
	l7RulePolicy   = "l7rule:"
	quotaPolicy    = "quota:"
	providerPolicy = "provider:"

	flavorPolicy         = "flavor:"
	flavorProfilePolicy  = "flavor-profile:"
	zonePolicy           = "availability-zone:"
	zoneProfilePolicy    = "availability-zone-profile:"
	providerFlavorPolicy = "provider-flavor:"
	providerZonePolicy   = "provider-availability-zone:"
)

// Credentials describe the token a request carries.
type Credentials struct {
	UserID          string
	UserDomainID    string
	ProjectID       string
	ProjectDomainID string
	DomainID        string
	System          bool
	Roles           []string
}

type Policy struct {
	enforcer *policy.Enforcer
}

func NewPolicy() (*Policy, error) {
	enforcer, err := policy.NewEnforcer(policyRules())
	if err != nil {
		return nil, err
	}
	return &Policy{enforcer: enforcer}, nil
}

func (p *Policy) isAdmin(caller Credentials) bool {
	values := caller.contextValues()
	return p.enforcer.Allowed(contextIsAdminRule, policy.Target(values), values)
}

func (p *Policy) allowed(caller Credentials, action, projectID string) bool {
	values := caller.contextValues()
	values["is_admin"] = p.isAdmin(caller)
	target := policy.Target{"project_id": nil}
	if projectID != "" {
		target["project_id"] = projectID
	}
	return p.enforcer.Allowed(actionPrefix+action, target, values)
}

func (p *Policy) authorize(caller Credentials, action, projectID string) error {
	if !p.allowed(caller, action, projectID) {
		return refuse(KindForbidden, "Policy does not allow this request to be performed.")
	}
	return nil
}

// listScope returns the project a list is limited to, or "" for every project.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/base.py
func (p *Policy) listScope(caller Credentials, resource, projectID string) (string, error) {
	if p.allowed(caller, resource+actionGetAllGlobal, projectID) {
		return projectID, nil
	}
	if projectID == "" {
		projectID = caller.ProjectID
	}
	if projectID == "" {
		return "", refuse(KindForbidden, "Policy does not allow this request to be performed.")
	}
	return projectID, p.authorize(caller, resource+actionGetAll, projectID)
}

func (c Credentials) contextValues() map[string]any {
	scoped := policy.Credentials{
		UserID:          c.UserID,
		UserDomainID:    c.UserDomainID,
		ProjectID:       c.ProjectID,
		ProjectDomainID: c.ProjectDomainID,
		DomainID:        c.DomainID,
		Roles:           slices.Clone(c.Roles),
	}
	if c.System {
		scoped.SystemScope = "all"
	}
	return scoped.Values()
}

func policyRules() []policy.RuleDefault {
	const (
		admin       = "rule:load-balancer:admin"
		read        = "rule:load-balancer:read"
		readGlobal  = "rule:load-balancer:read-global"
		write       = "rule:load-balancer:write"
		quotaRead   = "rule:load-balancer:read-quota"
		quotaGlobal = "rule:load-balancer:read-quota-global"
		quotaWrite  = "rule:load-balancer:write-quota"
	)
	rules := []policy.RuleDefault{
		{Name: "project-member", Check: "role:member and project_id:%(project_id)s"},
		{Name: "project-reader", Check: "role:reader and project_id:%(project_id)s"},
		{Name: contextIsAdminRule, Check: "role:admin"},
		{Name: "service", Check: "role:service"},
		{Name: "load-balancer:admin", Check: "is_admin:True or role:admin"},
		{Name: "load-balancer:global_observer", Check: "role:admin"},
		{Name: "load-balancer:member_and_owner", Check: "rule:project-member"},
		{Name: "load-balancer:observer_and_owner", Check: "rule:project-reader"},
		{Name: "load-balancer:quota-admin", Check: "role:admin"},
	}
	for i := range rules {
		rules[i].Source = octaviaPolicySource + "keystone_default_roles.py"
	}
	add := func(file string, checks ...[2]string) {
		for _, check := range checks {
			rules = append(rules, policy.RuleDefault{
				Name: check[0], Check: check[1], Source: octaviaPolicySource + file,
			})
		}
	}
	add("base.py",
		[2]string{"load-balancer:read", "rule:load-balancer:observer_and_owner or " +
			"rule:load-balancer:global_observer or rule:load-balancer:member_and_owner or " + admin},
		[2]string{"load-balancer:read-global", "rule:load-balancer:global_observer or " + admin},
		[2]string{"load-balancer:write", "rule:load-balancer:member_and_owner or " + admin},
		[2]string{"load-balancer:read-quota", "rule:load-balancer:observer_and_owner or " +
			"rule:load-balancer:global_observer or rule:load-balancer:member_and_owner or " +
			"rule:load-balancer:quota-admin or " + admin},
		[2]string{"load-balancer:read-quota-global", "rule:load-balancer:global_observer or " +
			"rule:load-balancer:quota-admin or " + admin},
		[2]string{"load-balancer:write-quota", "rule:load-balancer:quota-admin or " + admin},
	)
	action := func(resource, name, check string) [2]string {
		return [2]string{actionPrefix + resource + name, check}
	}
	add("loadbalancer.py",
		action(balancerPolicy, actionPost+securityGroupsPart, write),
		action(balancerPolicy, actionPut+securityGroupsPart, write),
		action(balancerPolicy, actionStats, read),
		action(balancerPolicy, actionStatus, read),
		action(balancerPolicy, actionFailover, admin),
	)
	add("listener.py", action(listenerPolicy, actionStats, read))
	files := map[string]string{
		balancerPolicy: "loadbalancer.py", listenerPolicy: "listener.py", poolPolicy: "pool.py",
		memberPolicy: "member.py", monitorPolicy: "healthmonitor.py",
		l7PolicyPolicy: "l7policy.py", l7RulePolicy: "l7rule.py",
	}
	for _, resource := range []string{
		balancerPolicy, listenerPolicy, poolPolicy, memberPolicy, monitorPolicy, l7PolicyPolicy, l7RulePolicy,
	} {
		list := read
		switch resource {
		case memberPolicy:
			list += " or rule:service"
		case l7RulePolicy:
		default:
			add(files[resource], action(resource, actionGetAllGlobal, readGlobal))
		}
		add(files[resource],
			action(resource, actionGetAll, list),
			action(resource, actionGetOne, read),
			action(resource, actionPost, write),
			action(resource, actionPut, write),
			action(resource, actionDelete, write),
		)
	}
	add("quota.py",
		action(quotaPolicy, actionGetAll, quotaRead),
		action(quotaPolicy, actionGetAllGlobal, quotaGlobal),
		action(quotaPolicy, actionGetOne, quotaRead),
		action(quotaPolicy, actionPut, quotaWrite),
		action(quotaPolicy, actionDelete, quotaWrite),
		action(quotaPolicy, actionDefaults, quotaRead),
	)
	add("provider.py", action(providerPolicy, actionGetAll, read))
	add("provider_flavor.py", action(providerFlavorPolicy, actionGetAll, admin))
	add("provider_availability_zone.py", action(providerZonePolicy, actionGetAll, admin))
	for _, offering := range []struct{ file, resource, view string }{
		{"flavor.py", flavorPolicy, read},
		{"flavor_profile.py", flavorProfilePolicy, admin},
		{"availability_zone.py", zonePolicy, read},
		{"availability_zone_profile.py", zoneProfilePolicy, admin},
	} {
		add(offering.file,
			action(offering.resource, actionGetAll, offering.view),
			action(offering.resource, actionGetOne, offering.view),
			action(offering.resource, actionPost, admin),
			action(offering.resource, actionPut, admin),
			action(offering.resource, actionDelete, admin),
		)
	}
	return rules
}
