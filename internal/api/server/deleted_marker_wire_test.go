package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func namesInBody(t *testing.T, items any) []string {
	t.Helper()
	names := []string{}
	for _, item := range items.([]any) {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	return names
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/common/pagination.py#L117-L118
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/database_tasks.py#L1212-L1230
func TestLoadBalancerListContinuesAfterADeletedMarkerWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	ids := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		ids[name] = caller.balancer(t, subnetID, name)["id"].(string)
	}
	status, _ := caller.send(t, http.MethodDelete, loadBalancerPath+"/loadbalancers/"+ids["b"], "")
	require.Equal(t, http.StatusNoContent, status)
	goneStatus, _ := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers/"+ids["b"], "")
	require.Equal(t, http.StatusNotFound, goneStatus)

	nextStatus, next := caller.send(t, http.MethodGet,
		loadBalancerPath+"/loadbalancers?sort=name&limit=2&marker="+ids["b"], "")
	previousStatus, previous := caller.send(t, http.MethodGet,
		loadBalancerPath+"/loadbalancers?sort=name&limit=2&page_reverse=True&marker="+ids["b"], "")
	unknownStatus, _ := caller.send(t, http.MethodGet,
		loadBalancerPath+"/loadbalancers?marker=00000000-0000-4000-8000-00000000dead", "")

	require.Equal(t, http.StatusOK, nextStatus, "%v", next)
	assert.Equal(t, []string{"c"}, namesInBody(t, next["loadbalancers"]))
	require.Equal(t, http.StatusOK, previousStatus, "%v", previous)
	assert.Equal(t, []string{"a"}, namesInBody(t, previous["loadbalancers"]))
	assert.Equal(t, http.StatusBadRequest, unknownStatus)
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/utils.py#L121-L131
func TestDNSZoneListContinuesAfterADeletedMarkerWire(t *testing.T) {
	w := newDNSWire(t)
	w.createZone("a.example.")
	deleted := w.createZone("b.example.")
	w.createZone("c.example.")
	w.send(http.MethodDelete, "/zones/"+deleted, "", http.StatusAccepted)
	w.send(http.MethodGet, "/zones/"+deleted, "", http.StatusNotFound)

	next, _ := w.send(http.MethodGet, "/zones?sort_key=name&limit=2&marker="+deleted, "", http.StatusOK)
	w.send(http.MethodGet, "/zones?marker=00000000-0000-4000-8000-00000000dead", "", http.StatusBadRequest)

	assert.Equal(t, []string{"c.example."}, namesInBody(t, next["zones"]))
}
