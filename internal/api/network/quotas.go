package network

import (
	"errors"
	"io"
	"net/http"
	"strings"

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
	RouterRoute       int `json:"router_route"`
	FloatingIP        int `json:"floatingip"`
	SecurityGroup     int `json:"security_group"`
	SecurityGroupRule int `json:"security_group_rule"`
	RBACPolicy        int `json:"rbac_policy"`
	Trunk             int `json:"trunk"`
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
	RouterRoute       quotaDetailBody `json:"router_route"`
	FloatingIP        quotaDetailBody `json:"floatingip"`
	SecurityGroup     quotaDetailBody `json:"security_group"`
	SecurityGroupRule quotaDetailBody `json:"security_group_rule"`
	RBACPolicy        quotaDetailBody `json:"rbac_policy"`
	Trunk             quotaDetailBody `json:"trunk"`
}

func (h handler) registerQuotas(router chi.Router) {
	router.Get(Path+"/quotas", h.withProject(withoutBody(h.listQuotas)))
	router.Post(Path+"/quotas", h.withIdentity(h.refuseQuotaCreate))
	router.Get(Path+"/quotas/{quotaProjectID}", h.withIdentity(withoutBody(h.showQuota)))
	router.Get(Path+"/quotas/{quotaProjectID}/default", h.withProject(withoutBody(h.showDefaultQuota)))
	router.Get(Path+"/quotas/{quotaProjectID}/details", h.withProject(withoutBody(h.showQuotaDetails)))
	router.Get(Path+"/quotas/{quotaProjectID}/details.json", h.withProject(withoutBody(h.showQuotaDetails)))
	router.Put(Path+"/quotas/{quotaProjectID}", h.withProject(h.updateQuota))
	router.Delete(Path+"/quotas/{quotaProjectID}", h.withProject(withoutBody(h.deleteQuota)))
}

// withoutBody fails on a request body as Neutron's quota controller does, whose
// read and delete methods take none.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/quotasv2.py#L82-L128
func withoutBody(next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if n, _ := io.ReadFull(r.Body, make([]byte, 1)); n > 0 {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		next(w, r, projectID)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L92
func (h handler) refuseQuotaCreate(w http.ResponseWriter, _ *http.Request, _ string) {
	writeError(w, http.StatusNotImplemented, "HTTPNotImplemented", "POST requests are not supported on this resource.")
}

func writeQuotaPolicyRefusal(w http.ResponseWriter, rule string) {
	writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "rule:"+rule+" is disallowed by policy")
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
	switch name := strings.TrimSuffix(pathParam(r, "quotaProjectID"), ".json"); name {
	case "tenant", "project":
		writeQuotaProject(w, name, projectID)
		return
	}
	h.withProject(h.showProjectQuota).ServeHTTP(w, r)
}

func writeQuotaProject(w http.ResponseWriter, name, projectID string) {
	if projectID == "" || projectID == app.NoProject {
		writeError(w, http.StatusBadRequest, "QuotaMissingTenant", "Tenant-id was missing from quota request.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]map[string]string{name: {name + "_id": projectID}})
}

// seesQuotaOf reports whether the caller reads the limits a project overrides.
// Neutron scopes the query to the token's project unless the caller holds the
// admin or service role.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/quota/driver.py#L56-L77
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/quota/driver.py#L135-L164
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/utils.py#L172-L191
func (c policyCaller) seesQuotaOf(projectID, quotaProjectID string) bool {
	return c.global || quotaProjectID == projectID
}

func (h handler) showProjectQuota(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.quotaReadAllowed(w, r, projectID) {
		return
	}
	quotaProjectID := pathParam(r, "quotaProjectID")
	if !h.policyCaller(r).seesQuotaOf(projectID, quotaProjectID) {
		writeQuota(w, app.DefaultQuota())
		return
	}
	writeQuota(w, h.service.Quota(quotaProjectID))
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
		RouterRoute:       detail(details.Limit.RouterRoute, details.Used.RouterRoute),
		FloatingIP:        detail(details.Limit.FloatingIP, details.Used.FloatingIP),
		SecurityGroup:     detail(details.Limit.SecurityGroup, details.Used.SecurityGroup),
		SecurityGroupRule: detail(details.Limit.SecurityGroupRule, details.Used.SecurityGroupRule),
		RBACPolicy:        detail(details.Limit.RBACPolicy, details.Used.RBACPolicy),
		Trunk:             detail(details.Limit.Trunk, details.Used.Trunk),
	}})
}

func writeQuota(w http.ResponseWriter, quota app.QuotaSet) {
	writeJSON(w, http.StatusOK, struct {
		Quota quotaBody `json:"quota"`
	}{Quota: quotaBody(quota)})
}
