package compute

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	maxServerGroupPage           = 1000
	serverGroupRulesMicroversion = 64
	maxServerPerHostRule         = "max_server_per_host"
)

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

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L42-L50
func (h handler) hideForeignGroups(server *appcompute.ServerDetail) {
	foreign := func(groupID string) bool {
		projectID, found := h.serverGroups.Owner(groupID)
		return found && projectID != server.ProjectID
	}
	server.ServerGroups = slices.DeleteFunc(slices.Clone(server.ServerGroups), foreign)
	if slices.ContainsFunc(server.SchedulerHints["group"], foreign) {
		server.SchedulerHints = maps.Clone(server.SchedulerHints)
		delete(server.SchedulerHints, "group")
	}
}

func (h handler) createServerGroup(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "server group")
	if !ok || !validateNovaBody(w, body, createServerGroupSchema(scope.version)) {
		return
	}
	request := serverGroupRequestOf(body)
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
	offset, limit, err := limitedPage(webob.Query(r.URL.RawQuery))
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.authorizeProject(w, scope, "os_compute_api:os-server-groups:index") {
		return
	}
	groups := h.serverGroups.List(scope.projectID)
	if webob.Query(r.URL.RawQuery).Has("all_projects") && h.policy.Authorize("context_is_admin", scope.credentials, nil) == nil {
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

func serverGroupRequestOf(body pyValue) serverGroupRequest {
	group := body.fields["server_group"]
	request := serverGroupRequest{name: group.fields["name"].text, policy: group.fields["policy"].text}
	if policies, ok := group.field("policies"); ok {
		request.policy = policies.items[0].text
	}
	if value, ok := group.fields["rules"].field(maxServerPerHostRule); ok {
		limit := math.MaxInt
		if parsed, err := strconv.Atoi(strings.TrimSpace(value.text)); err == nil {
			limit = parsed
		} else if value.kind == pyInt || value.kind == pyFloat {
			limit = int(min(value.number, math.MaxInt32))
		}
		request.maxServerPerHost = &limit
	}
	return request
}

func limitedPage(query url.Values) (int, int, error) {
	offset, limit := 0, maxServerGroupPage
	for _, field := range []string{"limit", "offset"} {
		values := query[field]
		if fault := nonNegativeQueryFault(query, field); fault != "" {
			return 0, 0, errors.New(fault)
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
