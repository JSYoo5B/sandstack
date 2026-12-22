package network

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type securityGroupBody struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Description string                  `json:"description"`
	ProjectID   string                  `json:"project_id"`
	TenantID    string                  `json:"tenant_id"`
	Stateful    bool                    `json:"stateful"`
	Shared      bool                    `json:"shared"`
	Rules       []securityGroupRuleBody `json:"security_group_rules"`
	Tags        []string                `json:"tags"`
	standardAttributesBody
}

type securityGroupRuleBody struct {
	ID                   string    `json:"id"`
	Description          *string   `json:"description"`
	SecurityGroupID      string    `json:"security_group_id"`
	ProjectID            string    `json:"project_id"`
	TenantID             string    `json:"tenant_id"`
	Direction            string    `json:"direction"`
	EtherType            string    `json:"ethertype"`
	Protocol             *string   `json:"protocol"`
	PortRangeMin         *int      `json:"port_range_min"`
	PortRangeMax         *int      `json:"port_range_max"`
	RemoteGroupID        *string   `json:"remote_group_id"`
	RemoteIPPrefix       *string   `json:"remote_ip_prefix"`
	RemoteAddressGroupID *string   `json:"remote_address_group_id"`
	NormalizedCIDR       *string   `json:"normalized_cidr"`
	BelongsToDefault     *bool     `json:"belongs_to_default_sg"`
	StandardAttrID       *int64    `json:"standard_attr_id,omitempty"`
	Tags                 *[]string `json:"tags,omitempty"`
	standardAttributesBody
}

type securityGroupResponse struct {
	Group securityGroupBody `json:"security_group"`
}

func (h handler) listSecurityGroups(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The security group list query is malformed.")
		return
	}
	for field := range query {
		switch field {
		case "id", "name", "description", "stateful", "shared", "tenant_id", "project_id",
			"limit", "marker", "page_reverse", "sort_key", "sort_dir",
			"tags", "tags-any", "not-tags", "not-tags-any", "fields":
		default:
			writeError(w, http.StatusBadRequest, "BadRequest", "The security group list query contains an unsupported filter.")
			return
		}
	}
	states, err := parseNativeBooleanFilters(query["stateful"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	sharedStates, err := parseNativeBooleanFilters(query["shared"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	tenantIDs := query["tenant_id"]
	if query.Has("project_id") {
		tenantIDs = nil
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, securityGroupSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	page, err := h.service.ListSecurityGroupsPage(projectID, app.SecurityGroupFilter{
		IDs:            query["id"],
		Names:          query["name"],
		Descriptions:   query["description"],
		StatefulStates: states,
		SharedStates:   sharedStates,
		ProjectIDs:     query["project_id"],
		TenantIDs:      tenantIDs,
		Tags:           parseTagFilter(query),
		AllProjects:    caller.global,
	}, app.SecurityGroupPageOptions{PageOptions: options})
	if writeSecurityGroupRuleQuotaError(w, err) {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to list the security groups.")
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, group := range page.Items {
		target, _ := h.service.SecurityGroupTarget(projectID, group.ID)
		if !caller.allowed("get_security_group", target) {
			continue
		}
		item := describeListedSecurityGroup(group)
		item.Shared = h.service.SecurityGroupShared(projectID, group.ID)
		items = append(items, selectFields(item, fields))
	}
	writeJSON(w, http.StatusOK, struct {
		Groups []any      `json:"security_groups"`
		Links  []pageLink `json:"security_groups_links,omitempty"`
	}{
		Groups: items,
		Links:  h.pageLinks(r, Path+"/security-groups", page.PageLinks),
	})
}

func writeSecurityGroupNotFound(w http.ResponseWriter, groupID string) {
	writeError(w, http.StatusNotFound, "SecurityGroupNotFound", fmt.Sprintf("Security group %s does not exist", groupID))
}

func writeSecurityGroupRuleNotFound(w http.ResponseWriter, ruleID string) {
	writeError(w, http.StatusNotFound, "SecurityGroupRuleNotFound",
		fmt.Sprintf("Security group rule %s does not exist", ruleID))
}

func (h handler) showSecurityGroup(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	target, found := h.service.SecurityGroupTarget(projectID, pathParam(r, "groupID"))
	group, err := h.service.GetSecurityGroup(caller.acting(projectID, target, found), pathParam(r, "groupID"))
	switch {
	case errors.Is(err, app.ErrSecurityGroupNotFound):
		writeSecurityGroupNotFound(w, pathParam(r, "groupID"))
	case err != nil:
		writeError(w, http.StatusInternalServerError, "NeutronError", "Unable to read the security group.")
	case !caller.authorizeShow(w, "get_security_group", target):
	default:
		writeJSON(w, http.StatusOK, struct {
			Group any `json:"security_group"`
		}{Group: selectFields(h.describeSecurityGroup(projectID, group), requestedFields(r.URL.Query()))})
	}
}

func (h handler) describeSecurityGroup(projectID string, group domain.SecurityGroup) securityGroupBody {
	body := describeSecurityGroup(group)
	body.Shared = h.service.SecurityGroupShared(projectID, group.ID)
	return body
}

func describeSecurityGroup(group domain.SecurityGroup) securityGroupBody {
	belongsToDefault := group.Name == "default"
	return describeSecurityGroupWithRules(group, &belongsToDefault)
}

func describeListedSecurityGroup(group domain.SecurityGroup) securityGroupBody {
	return describeSecurityGroupWithRules(group, nil)
}

func describeSecurityGroupWithRules(group domain.SecurityGroup, belongsToDefault *bool) securityGroupBody {
	ordered := slices.SortedFunc(slices.Values(group.Rules), func(a, b domain.SecurityGroupRule) int {
		return strings.Compare(a.ID, b.ID)
	})
	rules := make([]securityGroupRuleBody, len(ordered))
	for i, rule := range ordered {
		rules[i] = describeSecurityGroupRule(rule, group.ID, group.ProjectID)
		rules[i].BelongsToDefault = belongsToDefault
		rules[i].StandardAttrID = &rule.StandardAttrID
		rules[i].Tags = &[]string{}
	}
	return securityGroupBody{
		ID:                     group.ID,
		Name:                   group.Name,
		Description:            group.Description,
		ProjectID:              group.ProjectID,
		TenantID:               group.ProjectID,
		Stateful:               group.Stateful,
		Rules:                  rules,
		Tags:                   describeTags(group.Tags),
		standardAttributesBody: describeStandardAttributes(group.StandardAttributes),
	}
}

func describeSecurityGroupRule(rule domain.SecurityGroupRule, groupID, projectID string) securityGroupRuleBody {
	body := securityGroupRuleBody{
		ID:                     rule.ID,
		SecurityGroupID:        groupID,
		ProjectID:              projectID,
		TenantID:               projectID,
		Direction:              rule.Direction,
		EtherType:              rule.EtherType,
		standardAttributesBody: describeStandardAttributes(rule.StandardAttributes),
	}
	if !rule.NullDescription {
		body.Description = &rule.Description
	}
	if rule.RemoteGroupID != "" {
		body.RemoteGroupID = &rule.RemoteGroupID
	}
	if rule.RemoteAddressGroupID != "" {
		body.RemoteAddressGroupID = &rule.RemoteAddressGroupID
	}
	if rule.Protocol != "" {
		body.Protocol = &rule.Protocol
	}
	body.PortRangeMin = rule.PortRangeMin
	body.PortRangeMax = rule.PortRangeMax
	if rule.RemoteIPPrefix.IsValid() {
		prefix := rule.RemoteIPPrefix.String()
		normalized := rule.RemoteIPPrefix.Masked().String()
		body.RemoteIPPrefix = &prefix
		body.NormalizedCIDR = &normalized
	}
	return body
}
