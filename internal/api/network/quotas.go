package network

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func writeSecurityGroupRuleQuotaError(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, app.ErrSecurityGroupRuleOverQuota) {
		return false
	}
	writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['security_group_rule'].")
	return true
}

type quotaBody struct {
	Network           int `json:"network"`
	Subnet            int `json:"subnet"`
	SubnetPool        int `json:"subnetpool"`
	Port              int `json:"port"`
	Router            int `json:"router"`
	FloatingIP        int `json:"floatingip"`
	SecurityGroup     int `json:"security_group"`
	SecurityGroupRule int `json:"security_group_rule"`
	RBACPolicy        int `json:"rbac_policy"`
}

type quotaDetailBody struct {
	Limit    int `json:"limit"`
	Used     int `json:"used"`
	Reserved int `json:"reserved"`
}

type quotaDetailsBody struct {
	Network           quotaDetailBody `json:"network"`
	Subnet            quotaDetailBody `json:"subnet"`
	SubnetPool        quotaDetailBody `json:"subnetpool"`
	Port              quotaDetailBody `json:"port"`
	Router            quotaDetailBody `json:"router"`
	FloatingIP        quotaDetailBody `json:"floatingip"`
	SecurityGroup     quotaDetailBody `json:"security_group"`
	SecurityGroupRule quotaDetailBody `json:"security_group_rule"`
	RBACPolicy        quotaDetailBody `json:"rbac_policy"`
}

func (h handler) registerQuotas(router chi.Router) {
	router.Get(Path+"/quotas", h.withProject(refuseQuotaPolicy("get_quota")))
	router.Get(Path+"/quotas/{quotaProjectID}", h.withProject(withEmptyQuery(h.showQuota)))
	router.Get(Path+"/quotas/{quotaProjectID}/default", h.withProject(withEmptyQuery(h.showDefaultQuota)))
	router.Get(Path+"/quotas/{quotaProjectID}/details", h.withProject(withEmptyQuery(h.showQuotaDetails)))
	router.Get(Path+"/quotas/{quotaProjectID}/details.json", h.withProject(withEmptyQuery(h.showQuotaDetails)))
	router.Put(Path+"/quotas/{quotaProjectID}", h.withProject(refuseQuotaPolicy("update_quota")))
	router.Delete(Path+"/quotas/{quotaProjectID}", h.withProject(refuseQuotaPolicy("delete_quota")))
}

func refuseQuotaPolicy(rule string) projectHandler {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		writeQuotaPolicyRefusal(w, rule)
	}
}

func writeQuotaPolicyRefusal(w http.ResponseWriter, rule string) {
	writeError(w, http.StatusForbidden, "PolicyNotAuthorized", rule+" is disallowed by policy")
}

func (h handler) quotaReadAllowed(w http.ResponseWriter, r *http.Request, projectID string) bool {
	if pathParam(r, "quotaProjectID") == projectID ||
		h.policyCaller(r).allowed("get_quota", policy.Target{"project_id": projectID}) {
		return true
	}
	writeQuotaPolicyRefusal(w, "get_quota")
	return false
}

func (h handler) showQuota(w http.ResponseWriter, r *http.Request, projectID string) {
	if h.quotaReadAllowed(w, r, projectID) {
		writeQuota(w, h.service.Quota(pathParam(r, "quotaProjectID")))
	}
}

func (h handler) showDefaultQuota(w http.ResponseWriter, r *http.Request, projectID string) {
	if h.quotaReadAllowed(w, r, projectID) {
		writeQuota(w, app.DefaultQuota())
	}
}

func (h handler) showQuotaDetails(w http.ResponseWriter, r *http.Request, projectID string) {
	if pathParam(r, "quotaProjectID") != projectID && !app.IsAdmin(h.policyCaller(r).credentials) {
		writeError(w, http.StatusForbidden, "AdminRequired",
			"User does not have admin privileges: Only admin is authorized to access quotas for another project.")
		return
	}
	details := h.service.QuotaDetails(pathParam(r, "quotaProjectID"))
	detail := func(limit, used int) quotaDetailBody {
		return quotaDetailBody{Limit: limit, Used: used}
	}
	writeJSON(w, http.StatusOK, struct {
		Quota quotaDetailsBody `json:"quota"`
	}{Quota: quotaDetailsBody{
		Network:           detail(details.Limit.Network, details.Used.Network),
		Subnet:            detail(details.Limit.Subnet, details.Used.Subnet),
		SubnetPool:        detail(details.Limit.SubnetPool, details.Used.SubnetPool),
		Port:              detail(details.Limit.Port, details.Used.Port),
		Router:            detail(details.Limit.Router, details.Used.Router),
		FloatingIP:        detail(details.Limit.FloatingIP, details.Used.FloatingIP),
		SecurityGroup:     detail(details.Limit.SecurityGroup, details.Used.SecurityGroup),
		SecurityGroupRule: detail(details.Limit.SecurityGroupRule, details.Used.SecurityGroupRule),
		RBACPolicy:        detail(details.Limit.RBACPolicy, details.Used.RBACPolicy),
	}})
}

func writeQuota(w http.ResponseWriter, quota app.QuotaSet) {
	writeJSON(w, http.StatusOK, struct {
		Quota quotaBody `json:"quota"`
	}{Quota: quotaBody(quota)})
}
