package compute

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	maxServerGroupPage           = 1000
	serverGroupRulesMicroversion = 64
	maxServerPerHostRule         = "max_server_per_host"
)

var nonNegativeInteger = regexp.MustCompile(`^[0-9]+$`)

type serverGroupBody struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Policies []string          `json:"policies"`
	Members  []string          `json:"members"`
	Metadata map[string]string `json:"metadata"`
}

type serverGroupBodyV264 struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Policy  string         `json:"policy"`
	Rules   map[string]int `json:"rules"`
	Members []string       `json:"members"`
}

type serverGroupRequest struct {
	name             string
	policy           string
	maxServerPerHost *int
}

type serverGroupResponse struct {
	ServerGroup any `json:"server_group"`
}

func versionedServerGroup(group domaincompute.ServerGroup, version microversion) any {
	var fields []viewField
	if version.atLeast(13) {
		fields = []viewField{{key: "project_id", value: group.ProjectID}, {key: "user_id", value: group.UserID}}
	}
	if version.atLeast(serverGroupRulesMicroversion) {
		rules := map[string]int{}
		if group.MaxServerPerHost != nil {
			rules[maxServerPerHostRule] = *group.MaxServerPerHost
		}
		return versionedView(serverGroupBodyV264{
			ID: group.ID, Name: group.Name, Policy: group.Policy, Rules: rules, Members: group.Members,
		}, fields)
	}
	return versionedView(formatServerGroup(group), fields)
}

func formatServerGroup(group domaincompute.ServerGroup) serverGroupBody {
	return serverGroupBody{
		ID:       group.ID,
		Name:     group.Name,
		Policies: []string{group.Policy},
		Members:  group.Members,
		Metadata: map[string]string{},
	}
}

func (h handler) createServerGroup(w http.ResponseWriter, r *http.Request, scope requestScope) {
	data, ok := readRequestBody(w, r, "server group")
	if !ok {
		return
	}
	request, err := parseServerGroupRequest(data, scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.authorizeProject(w, scope, "os_compute_api:os-server-groups:create") {
		return
	}
	group, err := h.serverGroups.Create(scope.actionRequest(), request.name, request.policy, request.maxServerPerHost)
	if err != nil {
		writeServerGroupError(w, err, "")
		return
	}
	writeJSON(w, http.StatusOK, serverGroupResponse{ServerGroup: versionedServerGroup(group, scope.version)})
}

func (h handler) listServerGroups(w http.ResponseWriter, r *http.Request, scope requestScope) {
	offset, limit, err := serverGroupPage(r.URL.Query())
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.authorizeProject(w, scope, "os_compute_api:os-server-groups:index") {
		return
	}
	groups := h.serverGroups.List(scope.projectID)
	if r.URL.Query().Has("all_projects") && h.policy.Authorize("context_is_admin", scope.credentials, nil) == nil {
		if !h.authorizeProject(w, scope, "os_compute_api:os-server-groups:index:all_projects") {
			return
		}
		groups = h.serverGroups.ListAll()
	}
	offset = min(offset, len(groups))
	groups = groups[offset:min(len(groups), offset+limit)]
	response := struct {
		ServerGroups []any `json:"server_groups"`
	}{ServerGroups: make([]any, len(groups))}
	for i, group := range groups {
		response.ServerGroups[i] = versionedServerGroup(group, scope.version)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showServerGroup(w http.ResponseWriter, r *http.Request, scope requestScope) {
	groupID := pathParam(r, "serverGroupID")
	scope, allowed := h.authorizeServerGroup(w, scope, groupID, "os_compute_api:os-server-groups:show")
	if !allowed {
		return
	}
	group, err := h.serverGroups.Get(scope.projectID, groupID)
	if err != nil {
		writeServerGroupError(w, err, groupID)
		return
	}
	writeJSON(w, http.StatusOK, serverGroupResponse{ServerGroup: versionedServerGroup(group, scope.version)})
}

func (h handler) deleteServerGroup(w http.ResponseWriter, r *http.Request, scope requestScope) {
	groupID := pathParam(r, "serverGroupID")
	scope, allowed := h.authorizeServerGroup(w, scope, groupID, "os_compute_api:os-server-groups:delete")
	if !allowed {
		return
	}
	if err := h.serverGroups.Delete(scope.projectID, groupID); err != nil {
		writeServerGroupError(w, err, groupID)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusNoContent)
}

func writeServerGroupError(w http.ResponseWriter, err error, groupID string) {
	switch {
	case errors.Is(err, appcompute.ErrServerGroupNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Instance group "+groupID+" could not be found.")
	case errors.Is(err, appcompute.ErrServerGroupQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrServerGroupRules):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the server group request.")
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L22-L77
func parseServerGroupRequest(data []byte, version microversion) (serverGroupRequest, error) {
	envelope, err := readUniqueObject(data)
	if err != nil {
		return serverGroupRequest{}, errors.New("Expected a JSON object with a server_group object.")
	}
	for key := range envelope {
		if key != "server_group" {
			return serverGroupRequest{}, errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}
	raw, ok := envelope["server_group"]
	if !ok {
		return serverGroupRequest{}, errors.New("'server_group' is a required property.")
	}
	fields, err := readUniqueObject(raw)
	if err != nil {
		return serverGroupRequest{}, errors.New("Invalid input for field 'server_group'.")
	}
	known := []string{"name", "policies"}
	if version.atLeast(serverGroupRulesMicroversion) {
		known = []string{"name", "policy", "rules"}
	}
	for key := range fields {
		if !slices.Contains(known, key) {
			return serverGroupRequest{}, errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}
	var request serverGroupRequest
	if request.name, err = parseNameField(fields, "name", true); err != nil {
		return serverGroupRequest{}, err
	}
	if version.atLeast(serverGroupRulesMicroversion) {
		if request.policy, err = parseServerGroupPolicy(fields, "policy", version); err != nil {
			return serverGroupRequest{}, err
		}
		if request.maxServerPerHost, err = parseServerGroupRules(fields["rules"]); err != nil {
			return serverGroupRequest{}, err
		}
		return request, nil
	}
	policies, ok := fields["policies"]
	if !ok {
		return serverGroupRequest{}, errors.New("'policies' is a required property.")
	}
	var items []json.RawMessage
	if json.Unmarshal(policies, &items) != nil || len(items) != 1 {
		return serverGroupRequest{}, errors.New("Invalid input for field 'policies'.")
	}
	if items[0][0] != '"' {
		return serverGroupRequest{}, errors.New("Invalid input for field 'policies'.")
	}
	request.policy, err = parseServerGroupPolicy(map[string]json.RawMessage{"0": items[0]}, "0", version)
	return request, err
}

func parseServerGroupPolicy(fields map[string]json.RawMessage, field string, version microversion) (string, error) {
	raw, ok := fields[field]
	if !ok {
		return "", errors.New("'" + field + "' is a required property.")
	}
	var policy string
	if json.Unmarshal(raw, &policy) != nil || raw[0] != '"' {
		return "", errors.New("Invalid input for field '" + field + "'.")
	}
	allowed := []string{domaincompute.PolicyAntiAffinity, domaincompute.PolicyAffinity}
	if version.atLeast(15) {
		allowed = append(allowed, domaincompute.PolicySoftAntiAffinity, domaincompute.PolicySoftAffinity)
	}
	if !slices.Contains(allowed, policy) {
		quoted := make([]string, len(allowed))
		for i, name := range allowed {
			quoted[i] = pythonRepr(name)
		}
		return "", fmt.Errorf("Invalid input for field/attribute %s. Value: %s. %s is not one of [%s]",
			field, policy, pythonRepr(policy), strings.Join(quoted, ", "))
	}
	return policy, nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L151-L160
func parseServerGroupRules(raw json.RawMessage) (*int, error) {
	if raw == nil {
		return nil, nil
	}
	invalid := errors.New("Invalid input for field 'rules'.")
	rules, err := readUniqueObject(raw)
	if err != nil {
		return nil, invalid
	}
	for key := range rules {
		if key != maxServerPerHostRule {
			return nil, errors.New("Additional properties are not allowed ('" + key + "' was unexpected).")
		}
	}
	value, ok := rules[maxServerPerHostRule]
	if !ok {
		return nil, nil
	}
	var text string
	if json.Unmarshal(value, &text) != nil {
		var number json.Number
		if json.Unmarshal(value, &number) != nil {
			return nil, invalid
		}
		parsed, err := strconv.Atoi(number.String())
		if err != nil || parsed < 1 {
			return nil, invalid
		}
		return &parsed, nil
	}
	if !nonNegativeInteger.MatchString(text) {
		return nil, invalid
	}
	parsed, err := strconv.Atoi(text)
	if err != nil {
		return nil, invalid
	}
	return &parsed, nil
}

func serverGroupPage(query url.Values) (int, int, error) {
	offset, limit := 0, maxServerGroupPage
	for _, field := range []string{"offset", "limit"} {
		values := query[field]
		for _, value := range values {
			if !nonNegativeInteger.MatchString(value) {
				return 0, 0, errors.New("Invalid input for query parameters " + field + ".")
			}
		}
		if len(values) == 0 {
			continue
		}
		number, err := strconv.Atoi(values[len(values)-1])
		if err != nil {
			number = math.MaxInt
		}
		if field == "offset" {
			offset = number
		} else if number > 0 {
			limit = min(number, maxServerGroupPage)
		}
	}
	return offset, limit, nil
}

func pythonRepr(text string) string {
	quote := '\''
	if strings.ContainsRune(text, '\'') && !strings.ContainsRune(text, '"') {
		quote = '"'
	}
	var out strings.Builder
	out.WriteRune(quote)
	for _, r := range text {
		switch {
		case r == quote || r == '\\':
			out.WriteRune('\\')
			out.WriteRune(r)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case r < 0x100 && !unicode.IsPrint(r):
			fmt.Fprintf(&out, `\x%02x`, r)
		case !unicode.IsPrint(r) && r < 0x10000:
			fmt.Fprintf(&out, `\u%04x`, r)
		case !unicode.IsPrint(r):
			fmt.Fprintf(&out, `\U%08x`, r)
		default:
			out.WriteRune(r)
		}
	}
	out.WriteRune(quote)
	return out.String()
}
