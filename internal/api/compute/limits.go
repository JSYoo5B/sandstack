package compute

import (
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type absoluteLimitsBody struct {
	MaxTotalInstances       int  `json:"maxTotalInstances"`
	MaxTotalCores           int  `json:"maxTotalCores"`
	MaxTotalRAMSize         int  `json:"maxTotalRAMSize"`
	MaxServerMeta           int  `json:"maxServerMeta"`
	MaxImageMeta            *int `json:"maxImageMeta,omitempty"`
	MaxPersonality          *int `json:"maxPersonality,omitempty"`
	MaxPersonalitySize      *int `json:"maxPersonalitySize,omitempty"`
	MaxTotalKeypairs        int  `json:"maxTotalKeypairs"`
	MaxServerGroups         int  `json:"maxServerGroups"`
	MaxServerGroupMembers   int  `json:"maxServerGroupMembers"`
	MaxTotalFloatingIps     *int `json:"maxTotalFloatingIps,omitempty"`
	MaxSecurityGroups       *int `json:"maxSecurityGroups,omitempty"`
	MaxSecurityGroupRules   *int `json:"maxSecurityGroupRules,omitempty"`
	TotalRAMUsed            int  `json:"totalRAMUsed"`
	TotalCoresUsed          int  `json:"totalCoresUsed"`
	TotalInstancesUsed      int  `json:"totalInstancesUsed"`
	TotalFloatingIpsUsed    *int `json:"totalFloatingIpsUsed,omitempty"`
	TotalSecurityGroupsUsed *int `json:"totalSecurityGroupsUsed,omitempty"`
	TotalServerGroupsUsed   int  `json:"totalServerGroupsUsed"`
}

type limitsBody struct {
	Rate     []any              `json:"rate"`
	Absolute absoluteLimitsBody `json:"absolute"`
}

func (h handler) showLimits(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:limits", policy.Target{}) {
		return
	}
	projectID := scope.projectID
	if query := webob.Query(r.URL.RawQuery); query.Has("tenant_id") {
		projectID = lastValue(query["tenant_id"])
		if !h.authorize(w, scope, "os_compute_api:limits:other_project", nil) {
			return
		}
	}

	if scope.projectID == "" && !scope.admin {
		writeFault(w, http.StatusForbidden, "forbidden", "Forbidden")
		return
	}
	limits := h.service.Limits(projectID)
	absolute := absoluteLimitsBody{
		MaxTotalInstances:     limits.Instances,
		MaxTotalCores:         limits.Cores,
		MaxTotalRAMSize:       limits.RAMMiB,
		MaxServerMeta:         limits.MetadataItems,
		MaxTotalKeypairs:      limits.KeyPairs,
		MaxServerGroups:       limits.ServerGroups,
		MaxServerGroupMembers: limits.ServerGroupMembers,
		TotalRAMUsed:          limits.Usage.RAMMiB,
		TotalCoresUsed:        limits.Usage.Cores,
		TotalInstancesUsed:    limits.Usage.Instances,
		TotalServerGroupsUsed: limits.Usage.ServerGroups,
	}
	if !scope.version.atLeast(36) {
		absolute.MaxTotalFloatingIps = &limits.FloatingIPs
		absolute.MaxSecurityGroups = &limits.SecurityGroups
		absolute.MaxSecurityGroupRules = &limits.SecurityGroupRules
		absolute.TotalFloatingIpsUsed = new(int)
		absolute.TotalSecurityGroupsUsed = new(int)
	}
	if !scope.version.atLeast(39) {
		absolute.MaxImageMeta = &limits.MetadataItems
	}
	if !scope.version.atLeast(personalityMicroversion) {
		absolute.MaxPersonality = &limits.InjectedFiles
		absolute.MaxPersonalitySize = &limits.InjectedFileContentBytes
	}
	writeJSON(w, http.StatusOK, struct {
		Limits limitsBody `json:"limits"`
	}{Limits: limitsBody{Rate: []any{}, Absolute: absolute}})
}
