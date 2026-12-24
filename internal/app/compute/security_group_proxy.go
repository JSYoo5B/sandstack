package compute

import (
	"cmp"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type securityGroupNetworks interface {
	ListSecurityGroups(projectID string, filter appnetwork.SecurityGroupFilter) ([]networkdomain.SecurityGroup, error)
	CreateSecurityGroup(projectID, name, description string, stateful bool) (networkdomain.SecurityGroup, error)
	UpdateSecurityGroup(
		projectID, groupID string, changes appnetwork.SecurityGroupUpdate, ifMatch ...*appnetwork.RevisionMatch,
	) (networkdomain.SecurityGroup, error)
	DeleteSecurityGroup(projectID, groupID string, ifMatch ...*appnetwork.RevisionMatch) error
	CreateSecurityGroupRule(
		projectID, groupID string, rule networkdomain.SecurityGroupRule,
	) (appnetwork.SecurityGroupRuleDetail, error)
	GetSecurityGroupRule(projectID, ruleID string) (appnetwork.SecurityGroupRuleDetail, error)
	DeleteSecurityGroupRule(projectID, ruleID string, ifMatch ...*appnetwork.RevisionMatch) error
}

type SecurityGroupCaller struct {
	ProjectID string
	Admin     bool
}

type SecurityGroupRulePort struct {
	Given   bool
	Numeric bool
	Value   int
}

type SecurityGroupRuleRequest struct {
	ParentGroupID string
	GroupID       *string
	Protocol      string
	FromPort      SecurityGroupRulePort
	ToPort        SecurityGroupRulePort
	CIDR          string
}

type securityGroupView struct {
	groups     []networkdomain.SecurityGroup
	references map[string]SecurityGroupReference
}

func (s *Servers) securityGroupView(caller SecurityGroupCaller) (securityGroupView, error) {
	groups, err := s.networks.ListSecurityGroups(caller.ProjectID,
		appnetwork.SecurityGroupFilter{AllProjects: caller.Admin})
	view := securityGroupView{groups: groups, references: map[string]SecurityGroupReference{}}
	for _, group := range groups {
		view.references[group.ID] = SecurityGroupReference{Name: group.Name, ProjectID: group.ProjectID}
	}
	return view, err
}

func (v securityGroupView) find(id string) (networkdomain.SecurityGroup, error) {
	index := slices.IndexFunc(v.groups, func(group networkdomain.SecurityGroup) bool { return group.ID == id })
	if index < 0 {
		return networkdomain.SecurityGroup{}, securityGroupError(ErrSecurityGroupNotFound,
			"Security group %s does not exist", id)
	}
	return v.groups[index], nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/security_group_api.py
func (s *Servers) SecurityGroupPage(
	caller SecurityGroupCaller, allProjects bool, offset, limit int,
) ([]ServerSecurityGroup, error) {
	view, err := s.securityGroupView(caller)
	if err != nil {
		return nil, err
	}
	listed := []networkdomain.SecurityGroup{}
	for _, group := range view.groups {
		if group.ProjectID == caller.ProjectID || (caller.Admin && allProjects) {
			listed = append(listed, group)
		}
	}
	listed = listed[min(offset, len(listed)):]
	listed = listed[:min(limit, len(listed))]
	result := make([]ServerSecurityGroup, len(listed))
	for i, group := range listed {
		result[i] = novaSecurityGroup(group, view.references)
	}
	slices.SortStableFunc(result, func(a, b ServerSecurityGroup) int {
		return cmp.Or(strings.Compare(a.ProjectID, b.ProjectID), strings.Compare(a.Name, b.Name))
	})
	return result, nil
}

func (s *Servers) SecurityGroup(caller SecurityGroupCaller, groupID string) (ServerSecurityGroup, error) {
	view, err := s.securityGroupView(caller)
	if err != nil {
		return ServerSecurityGroup{}, err
	}
	group, err := view.find(groupID)
	if err != nil {
		return ServerSecurityGroup{}, err
	}
	return novaSecurityGroup(group, view.references), nil
}

func (s *Servers) CreateSecurityGroup(
	caller SecurityGroupCaller, name, description string,
) (ServerSecurityGroup, error) {
	group, err := s.networks.CreateSecurityGroup(caller.ProjectID, name, description, true)
	switch {
	case errors.Is(err, appnetwork.ErrSecurityGroupDefaultName):
		return ServerSecurityGroup{}, securityGroupError(ErrSecurityGroupLimit, "Default security group already exists.")
	case errors.Is(err, appnetwork.ErrSecurityGroupOverQuota):
		return ServerSecurityGroup{}, securityGroupError(ErrSecurityGroupLimit,
			"Quota exceeded for resources: ['security_group'].")
	case errors.Is(err, appnetwork.ErrSecurityGroupRuleOverQuota):
		return ServerSecurityGroup{}, securityGroupError(ErrSecurityGroupLimit,
			"Quota exceeded for resources: ['security_group_rule'].")
	case err != nil:
		return ServerSecurityGroup{}, err
	}
	return novaSecurityGroup(group, nil), nil
}

func (s *Servers) UpdateSecurityGroup(
	caller SecurityGroupCaller, groupID, name, description string,
) (ServerSecurityGroup, error) {
	view, err := s.securityGroupView(caller)
	if err != nil {
		return ServerSecurityGroup{}, err
	}
	group, err := view.find(groupID)
	if err != nil {
		return ServerSecurityGroup{}, err
	}
	owner := caller.ProjectID
	if caller.Admin {
		owner = group.ProjectID
	}
	updated, err := s.networks.UpdateSecurityGroup(owner, groupID,
		appnetwork.SecurityGroupUpdate{Name: &name, Description: &description})
	switch {
	case errors.Is(err, appnetwork.ErrSecurityGroupForbidden):
		return ServerSecurityGroup{}, securityGroupError(ErrSecurityGroupUnexpected,
			"<class 'neutronclient.common.exceptions.Forbidden'>")
	case errors.Is(err, appnetwork.ErrSecurityGroupDefaultName),
		errors.Is(err, appnetwork.ErrSecurityGroupDefaultUpdate):
		return ServerSecurityGroup{}, securityGroupError(ErrSecurityGroupUnexpected,
			"<class 'neutronclient.common.exceptions.Conflict'>")
	case err != nil:
		return ServerSecurityGroup{}, err
	}
	return novaSecurityGroup(updated, view.references), nil
}

func (s *Servers) DeleteSecurityGroup(caller SecurityGroupCaller, groupID string) error {
	view, err := s.securityGroupView(caller)
	if err != nil {
		return err
	}
	group, err := view.find(groupID)
	if err != nil {
		return err
	}
	owner := caller.ProjectID
	if caller.Admin {
		owner = group.ProjectID
	}
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/securitygroup.py#L63-L86
	err = s.networks.DeleteSecurityGroup(owner, groupID)
	switch {
	case errors.Is(err, appnetwork.ErrSecurityGroupForbidden):
		return nil
	case errors.Is(err, appnetwork.ErrSecurityGroupDefaultDelete):
		return securityGroupError(ErrSecurityGroupInvalid, "Insufficient rights for removing default security group.")
	case errors.Is(err, appnetwork.ErrSecurityGroupInUse):
		return securityGroupError(ErrSecurityGroupInvalid, "Security Group %s in use.", groupID)
	}
	return err
}

func (s *Servers) CreateSecurityGroupRule(
	caller SecurityGroupCaller, request SecurityGroupRuleRequest,
) (ServerSecurityGroupRule, error) {
	var none ServerSecurityGroupRule
	view, err := s.securityGroupView(caller)
	if err != nil {
		return none, err
	}
	parent, err := view.find(request.ParentGroupID)
	if err != nil {
		return none, err
	}
	if request.GroupID != nil {
		if _, err := view.find(*request.GroupID); err != nil {
			return none, err
		}
	}
	rule, cidr, err := novaIngressRule(request)
	if err != nil {
		return none, err
	}
	if securityGroupRuleExists(novaSecurityGroup(parent, view.references), rule, cidr, request) {
		return none, securityGroupError(ErrSecurityGroupInvalid, "This rule already exists in group %s", parent.ID)
	}
	if rule.PortRangeMin == nil && rule.PortRangeMax != nil && rule.Protocol == "icmp" {
		return none, securityGroupError(ErrSecurityGroupInvalid,
			"ICMP code (port-range-max) %d is provided but ICMP type (port-range-min) is missing.", *rule.PortRangeMax)
	}
	if rule.PortRangeMin != nil && rule.PortRangeMax != nil && *rule.PortRangeMin == 1 && *rule.PortRangeMax == 65535 {
		rule.PortRangeMin, rule.PortRangeMax = nil, nil
	}

	owner := caller.ProjectID
	if caller.Admin {
		owner = parent.ProjectID
	}
	created, err := s.networks.CreateSecurityGroupRule(owner, parent.ID, rule)
	var exists *appnetwork.SecurityGroupRuleExistsError
	switch {
	case errors.As(err, &exists):
		return none, securityGroupError(ErrSecurityGroupLimit,
			"Security group rule already exists. Rule id is %s.", exists.RuleID)
	case errors.Is(err, appnetwork.ErrSecurityGroupRuleOverQuota):
		return none, securityGroupError(ErrSecurityGroupLimit,
			"Quota exceeded for resources: ['security_group_rule'].")
	case errors.Is(err, appnetwork.ErrSecurityGroupRuleForbidden):
		return none, securityGroupError(ErrSecurityGroupUnexpected,
			"<class 'neutronclient.common.exceptions.Forbidden'>")
	case err != nil:
		return none, err
	}
	parent.Rules = []networkdomain.SecurityGroupRule{created.Rule}
	return novaSecurityGroup(parent, view.references).Rules[0], nil
}

func novaIngressRule(request SecurityGroupRuleRequest) (networkdomain.SecurityGroupRule, string, error) {
	rule := networkdomain.SecurityGroupRule{Direction: "ingress", EtherType: "IPv4"}
	from, to, protocol := request.FromPort, request.ToPort, request.Protocol
	cidr := ""
	if request.GroupID != nil {
		rule.RemoteGroupID = *request.GroupID
		if !from.Given && !to.Given {
			switch strings.ToUpper(protocol) {
			case "ICMP":
				from = SecurityGroupRulePort{Given: true, Numeric: true, Value: -1}
				to = from
			case "TCP", "UDP":
				from = SecurityGroupRulePort{Given: true, Numeric: true, Value: 1}
				to = SecurityGroupRulePort{Given: true, Numeric: true, Value: 65535}
			}
		}
	} else {
		cidr = "0.0.0.0/0"
		if request.CIDR != "" {
			cidr = request.CIDR
			if decoded, err := url.PathUnescape(cidr); err == nil {
				cidr = decoded
			}
		}
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return rule, cidr, securityGroupError(ErrSecurityGroupInvalid, "%s is not a valid IP network.", cidr)
		}
		rule.RemoteIPPrefix = prefix
		if prefix.Addr().Is6() {
			rule.EtherType = "IPv6"
		}
	}

	if protocol == "" || !from.Given || !to.Given {
		if request.GroupID == nil {
			return rule, cidr, securityGroupError(ErrSecurityGroupInvalid, "Not enough parameters to build a valid rule.")
		}
	} else if err := applyRulePorts(&rule, protocol, from, to); err != nil {
		return rule, cidr, err
	}

	if address, bits, found := strings.Cut(cidr, "/"); found && bits == "0" && address != "0.0.0.0" && address != "::" {
		return rule, cidr, securityGroupError(ErrSecurityGroupInvalid, "Bad prefix for network in cidr %s", cidr)
	}
	return rule, cidr, nil
}

func applyRulePorts(
	rule *networkdomain.SecurityGroupRule, protocol string, from, to SecurityGroupRulePort,
) error {
	invalid := func(format string, args ...any) error {
		return securityGroupError(ErrSecurityGroupInvalid, format, args...)
	}
	upper := strings.ToUpper(protocol)
	if !from.Numeric || !to.Numeric {
		if upper == "ICMP" {
			return invalid("Invalid input received: Type and Code must be integers for ICMP protocol type")
		}
		return invalid("Invalid input received: To and From ports must be integers")
	}
	if upper != "TCP" && upper != "UDP" && upper != "ICMP" {
		return invalid("Invalid IP protocol %s.", protocol)
	}
	portRange := "Invalid port range " + strconv.Itoa(from.Value) + ":" + strconv.Itoa(to.Value) + ". "
	if upper == "ICMP" {
		if from.Value < -1 || from.Value > 255 || to.Value < -1 || to.Value > 255 {
			return invalid("%s", portRange+"For ICMP, the type:code must be valid")
		}
	} else if from.Value > to.Value {
		return invalid("%s", portRange+"Former value cannot be greater than the later")
	} else if from.Value < 1 || to.Value > 65535 {
		return invalid("%s", portRange+"Valid "+upper+" ports should be between 1-65535")
	}
	rule.Protocol = strings.ToLower(protocol)
	if upper == "ICMP" && rule.EtherType == "IPv6" {
		rule.Protocol = "ipv6-icmp"
	}
	if from.Value != -1 {
		rule.PortRangeMin = &from.Value
	}
	if to.Value != -1 {
		rule.PortRangeMax = &to.Value
	}
	return nil
}

// Nova compares the requested rule with the converted ingress rules, where a
// remote group rule carries no CIDR.
func securityGroupRuleExists(
	group ServerSecurityGroup, rule networkdomain.SecurityGroupRule, cidr string, request SecurityGroupRuleRequest,
) bool {
	if rule.RemoteGroupID != "" || rule.Protocol == "" {
		return false
	}
	return slices.ContainsFunc(group.Rules, func(existing ServerSecurityGroupRule) bool {
		return existing.RemoteGroup == nil && existing.CIDR == cidr &&
			existing.Protocol != nil && *existing.Protocol == request.Protocol &&
			existing.FromPort != nil && *existing.FromPort == request.FromPort.Value &&
			existing.ToPort != nil && *existing.ToPort == request.ToPort.Value
	})
}

func (s *Servers) DeleteSecurityGroupRule(caller SecurityGroupCaller, ruleID string) error {
	view, err := s.securityGroupView(caller)
	if err != nil {
		return err
	}
	owner := caller.ProjectID
	if caller.Admin {
		for _, group := range view.groups {
			if slices.ContainsFunc(group.Rules, func(rule networkdomain.SecurityGroupRule) bool {
				return rule.ID == ruleID
			}) {
				owner = group.ProjectID
			}
		}
	}
	err = s.networks.DeleteSecurityGroupRule(owner, ruleID)
	switch {
	case errors.Is(err, appnetwork.ErrSecurityGroupRuleNotFound),
		errors.Is(err, appnetwork.ErrSecurityGroupRuleForbidden):
		return securityGroupError(ErrSecurityGroupNotFound, "Security group rule %s does not exist", ruleID)
	}
	return err
}
