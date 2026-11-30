package compute

import (
	"net/http"
)

type absoluteLimitsBody struct {
	MaxTotalInstances       int `json:"maxTotalInstances"`
	MaxTotalCores           int `json:"maxTotalCores"`
	MaxTotalRAMSize         int `json:"maxTotalRAMSize"`
	MaxServerMeta           int `json:"maxServerMeta"`
	MaxImageMeta            int `json:"maxImageMeta"`
	MaxPersonality          int `json:"maxPersonality"`
	MaxPersonalitySize      int `json:"maxPersonalitySize"`
	MaxTotalKeypairs        int `json:"maxTotalKeypairs"`
	MaxServerGroups         int `json:"maxServerGroups"`
	MaxServerGroupMembers   int `json:"maxServerGroupMembers"`
	MaxTotalFloatingIps     int `json:"maxTotalFloatingIps"`
	MaxSecurityGroups       int `json:"maxSecurityGroups"`
	MaxSecurityGroupRules   int `json:"maxSecurityGroupRules"`
	TotalRAMUsed            int `json:"totalRAMUsed"`
	TotalCoresUsed          int `json:"totalCoresUsed"`
	TotalInstancesUsed      int `json:"totalInstancesUsed"`
	TotalFloatingIpsUsed    int `json:"totalFloatingIpsUsed"`
	TotalSecurityGroupsUsed int `json:"totalSecurityGroupsUsed"`
	TotalServerGroupsUsed   int `json:"totalServerGroupsUsed"`
}

type limitsBody struct {
	Rate     []any              `json:"rate"`
	Absolute absoluteLimitsBody `json:"absolute"`
}

func (h handler) showLimits(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if r.URL.Query().Has("tenant_id") {
		writeFault(w, http.StatusForbidden, "forbidden",
			"Policy doesn't allow os_compute_api:limits:other_project to be performed.")
		return
	}

	limits := h.service.Limits(scope.projectID)
	writeJSON(w, http.StatusOK, struct {
		Limits limitsBody `json:"limits"`
	}{Limits: limitsBody{
		Rate: []any{},
		Absolute: absoluteLimitsBody{
			MaxTotalInstances:     limits.Instances,
			MaxTotalCores:         limits.Cores,
			MaxTotalRAMSize:       limits.RAMMiB,
			MaxServerMeta:         limits.MetadataItems,
			MaxImageMeta:          limits.MetadataItems,
			MaxPersonality:        limits.InjectedFiles,
			MaxPersonalitySize:    limits.InjectedFileContentBytes,
			MaxTotalKeypairs:      limits.KeyPairs,
			MaxServerGroups:       limits.ServerGroups,
			MaxServerGroupMembers: limits.ServerGroupMembers,
			MaxTotalFloatingIps:   limits.FloatingIPs,
			MaxSecurityGroups:     limits.SecurityGroups,
			MaxSecurityGroupRules: limits.SecurityGroupRules,
			TotalRAMUsed:          limits.Usage.RAMMiB,
			TotalCoresUsed:        limits.Usage.Cores,
			TotalInstancesUsed:    limits.Usage.Instances,
			TotalServerGroupsUsed: limits.Usage.ServerGroups,
		},
	}})
}
