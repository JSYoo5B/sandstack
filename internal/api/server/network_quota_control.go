package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
)

func registerNetworkQuotaControls(router chi.Router, service *appnetwork.Service, projectExists func(string) bool) {
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/network-quota", service.SetNetworkQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/subnet-quota", service.SetSubnetQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/port-quota", service.SetPortQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/router-quota", service.SetRouterQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/floatingip-quota", service.SetFloatingIPQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/security-group-quota", service.SetSecurityGroupQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/rbac-policy-quota", service.SetRBACPolicyQuota, projectExists,
	)
	registerProjectQuotaControl(
		router, "/network/projects/{projectID}/security-group-rule-quota", service.SetSecurityGroupRuleQuota, projectExists,
	)
}

func registerProjectQuotaControl(
	router chi.Router, path string, setLimit func(string, *int) error, projectExists func(string) bool,
) {
	setQuota := func(w http.ResponseWriter, r *http.Request) {
		projectID := controlPathParam(r, "projectID")
		if !projectExists(projectID) {
			http.Error(w, "Project not found", http.StatusNotFound)
			return
		}
		var limit *int
		if r.Method == http.MethodPut {
			value, ok := decodeQuotaLimit(w, r)
			if !ok {
				http.Error(w, `Request body must be {"limit": N} with an integer from -1 to 2147483647`, http.StatusBadRequest)
				return
			}
			limit = &value
		}
		if err := setLimit(projectID, limit); err != nil {
			http.Error(w, "Invalid quota limit", http.StatusBadRequest)
			return
		}
		noContent(w, r)
	}
	router.Put(path, setQuota)
	router.Delete(path, setQuota)
}

func decodeQuotaLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.UseNumber()
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return 0, false
	}
	key, err := decoder.Token()
	if err != nil || key != "limit" {
		return 0, false
	}
	token, err := decoder.Token()
	number, ok := token.(json.Number)
	if err != nil || !ok {
		return 0, false
	}
	limit, err := number.Int64()
	if err != nil || limit < -1 || limit > 2147483647 {
		return 0, false
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return 0, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return 0, false
	}
	return int(limit), true
}
