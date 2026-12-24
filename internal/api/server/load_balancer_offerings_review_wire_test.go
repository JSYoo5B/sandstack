package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/flavor_profiles.py
func TestProfileUpdateChecksItsDataBeforeTheProfile(t *testing.T) {
	instance := startLoadBalancerServer(t)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	const missing = "/7a0ad0ae-4f0f-4b0c-a3cf-60e4b8a3f1d2"

	for _, kind := range []struct{ path, name, data string }{
		{"/flavorprofiles", "flavorprofile", "flavor_data"},
		{"/availabilityzoneprofiles", "availability_zone_profile", "availability_zone_data"},
	} {
		for body, want := range map[string]int{
			fmt.Sprintf(`{%q:{%q:"{"}}`, kind.name, kind.data):                            http.StatusBadRequest,
			fmt.Sprintf(`{%q:{%q:"{}","provider_name":"none"}}`, kind.name, kind.data):    http.StatusBadRequest,
			fmt.Sprintf(`{%q:{%q:"[]","provider_name":"amphora"}}`, kind.name, kind.data): http.StatusNotImplemented,
			fmt.Sprintf(`{%q:{%q:"{}","provider_name":"amphora"}}`, kind.name, kind.data): http.StatusNotFound,
			fmt.Sprintf(`{%q:{%q:"[]"}}`, kind.name, kind.data):                           http.StatusNotFound,
			fmt.Sprintf(`{%q:{"provider_name":"none"}}`, kind.name):                       http.StatusNotFound,
		} {
			status, answer := admin.send(t, http.MethodPut, loadBalancerPath+kind.path+missing, body)

			assert.Equal(t, want, status, "%s %v", body, answer)
		}
	}
}

func TestFlavoredLoadBalancerOutlivesTheMovesOfItsServers(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	subnet := caller.subnet(t)
	network := caller.show(t, "/network/v2.0/subnets/"+subnet, "subnet")["network_id"]
	profile := admin.create(t, loadBalancerPath+"/flavorprofiles", "flavorprofile", `{"flavorprofile":{`+
		`"name":"small","provider_name":"amphora","flavor_data":"{\"compute_flavor\": \"1\"}"}}`)["id"]
	flavor := admin.create(t, loadBalancerPath+"/flavors", "flavor", fmt.Sprintf(
		`{"flavor":{"name":"small","flavor_profile_id":%q}}`, profile))["id"].(string)
	servers, members := []string{}, ""
	for i, name := range []string{"resized", "shelved"} {
		status, booted := caller.send(t, http.MethodPost, computePath+"/servers", fmt.Sprintf(
			`{"server":{"name":%q,"flavorRef":"1","imageRef":%q,"networks":[{"uuid":%q}]}}`,
			name, fixtureImageID, network))
		require.Equal(t, http.StatusAccepted, status, "%v", booted)
		id := booted["server"].(map[string]any)["id"].(string)
		servers = append(servers, id)
		_, ports := caller.send(t, http.MethodGet, "/network/v2.0/ports?device_id="+id, "")
		address := ports["ports"].([]any)[0].(map[string]any)["fixed_ips"].([]any)[0].(map[string]any)["ip_address"]
		if i > 0 {
			members += ","
		}
		members += fmt.Sprintf(`{"name":%q,"address":%q,"protocol_port":80,"subnet_id":%q}`, name, address, subnet)
	}
	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"name":"web","vip_subnet_id":%q,"flavor_id":%q,"listeners":[{"name":"http",
		"protocol":"HTTP","protocol_port":80,"default_pool":{"name":"servers","protocol":"HTTP",
		"lb_algorithm":"ROUND_ROBIN","healthmonitor":{"type":"TCP","delay":5,"timeout":3,"max_retries":3},
		"members":[%s]}}]}}`, subnet, flavor, members))
	path := loadBalancerPath + "/loadbalancers/" + created["id"].(string)
	poolPath := loadBalancerPath + "/pools/" + created["pools"].([]any)[0].(map[string]any)["id"].(string)
	_, listed := caller.send(t, http.MethodGet, poolPath+"/members", "")
	memberIDs := map[string]string{}
	for _, item := range listed["members"].([]any) {
		memberIDs[item.(map[string]any)["name"].(string)] = item.(map[string]any)["id"].(string)
	}
	operating := func() []any {
		return []any{
			caller.show(t, path, "loadbalancer")["operating_status"],
			caller.show(t, poolPath, "pool")["operating_status"],
			caller.show(t, poolPath+"/members/"+memberIDs["resized"], "member")["operating_status"],
			caller.show(t, poolPath+"/members/"+memberIDs["shelved"], "member")["operating_status"],
		}
	}
	report := func(member, status string) {
		answered, _, body := request(t, instance, http.MethodPut,
			loadBalancerControlsPath+"/members/"+memberIDs[member]+"/operating-status",
			fmt.Sprintf(`{"operating_status":%q}`, status), adminHeaders)
		require.Equal(t, http.StatusNoContent, answered, "%s", body)
	}
	act := func(server, action string) {
		status, answer := caller.send(t, http.MethodPost, computePath+"/servers/"+server+"/action", action)
		require.Equal(t, http.StatusAccepted, status, "%v", answer)
	}

	before := operating()
	act(servers[0], `{"resize":{"flavorRef":"2"}}`)
	act(servers[1], `{"shelve":null}`)
	moved := operating()
	report("shelved", "ERROR")
	degraded := operating()
	failover, _ := admin.send(t, http.MethodPut, path+"/failover", "")
	still := operating()
	busy, _ := admin.send(t, http.MethodDelete, loadBalancerPath+"/flavors/"+flavor, "")
	act(servers[1], `{"unshelve":null}`)
	act(servers[0], `{"revertResize":null}`)
	report("shelved", "ONLINE")
	recovered := operating()
	for _, id := range servers {
		status, _ := caller.send(t, http.MethodDelete, computePath+"/servers/"+id, "")
		require.Equal(t, http.StatusNoContent, status)
	}
	orphaned := caller.show(t, path, "loadbalancer")
	deleted, _ := caller.send(t, http.MethodDelete, path+"?cascade=true", "")
	freed, _ := admin.send(t, http.MethodDelete, loadBalancerPath+"/flavors/"+flavor, "")
	_, left := caller.send(t, http.MethodGet, fmt.Sprintf("/network/v2.0/ports?network_id=%s", network), "")

	assert.Equal(t, flavor, created["flavor_id"])
	assert.Equal(t, []any{"ONLINE", "ONLINE", "ONLINE", "ONLINE"}, before)
	assert.Equal(t, before, moved)
	assert.Equal(t, []any{"DEGRADED", "DEGRADED", "ONLINE", "ERROR"}, degraded)
	assert.Equal(t, http.StatusAccepted, failover)
	assert.Equal(t, degraded, still)
	assert.Equal(t, http.StatusConflict, busy)
	assert.Equal(t, before, recovered)
	assert.Equal(t, "ACTIVE", orphaned["provisioning_status"])
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusNoContent, freed)
	assert.Empty(t, left["ports"])
}
