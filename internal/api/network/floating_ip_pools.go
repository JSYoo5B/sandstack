package network

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type floatingIPPoolBody struct {
	SubnetID   string `json:"subnet_id"`
	SubnetName string `json:"subnet_name"`
	NetworkID  string `json:"network_id"`
	CIDR       string `json:"cidr"`
	ProjectID  string `json:"project_id"`
	TenantID   string `json:"tenant_id"`
}

func (h handler) registerFloatingIPPools(router chi.Router) {
	router.Get(Path+"/floatingip_pools", h.withProject(h.listFloatingIPPools))
}

func (h handler) listFloatingIPPools(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The floating IP pool list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, floatingIPPoolFilters...) {
		return
	}
	response := struct {
		Pools []any `json:"floatingip_pools"`
	}{Pools: []any{}}
	if h.policyCaller(r).allowed("get_floatingip_pool", policy.Target{"project_id": projectID}) {
		for _, subnet := range h.service.FloatingIPPools() {
			response.Pools = append(response.Pools, selectFields(floatingIPPoolBody{
				SubnetID: subnet.ID, SubnetName: subnet.Name, NetworkID: subnet.NetworkID,
				CIDR: subnet.CIDR.String(), ProjectID: projectID, TenantID: projectID,
			}, requestedFields(query)))
		}
	}
	writeJSON(w, http.StatusOK, response)
}
