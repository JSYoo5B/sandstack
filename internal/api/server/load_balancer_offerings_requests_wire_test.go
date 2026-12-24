package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// flavor creates a profile with the settings and a flavor made from it.
func (c loadBalancerCaller) flavor(t *testing.T, name, settings string) string {
	t.Helper()
	profile := c.create(t, loadBalancerPath+"/flavorprofiles", "flavorprofile", fmt.Sprintf(
		`{"flavorprofile":{"name":%q,"provider_name":"amphora","flavor_data":%q}}`, name, settings))
	return c.create(t, loadBalancerPath+"/flavors", "flavor", fmt.Sprintf(
		`{"flavor":{"name":%q,"flavor_profile_id":%q}}`, name, profile["id"]))["id"].(string)
}

func (c loadBalancerCaller) zone(t *testing.T, name, settings string) {
	t.Helper()
	profile := c.create(t, loadBalancerPath+"/availabilityzoneprofiles", "availability_zone_profile", fmt.Sprintf(
		`{"availability_zone_profile":{"name":%q,"provider_name":"amphora","availability_zone_data":%q}}`,
		name, settings))
	c.create(t, loadBalancerPath+"/availabilityzones", "availability_zone", fmt.Sprintf(
		`{"availability_zone":{"name":%q,"availability_zone_profile_id":%q}}`, name, profile["id"]))
}

func loadBalancerAdmin(t *testing.T, instance *httptest.Server) loadBalancerCaller {
	t.Helper()
	return loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types/member.py#L111-L128
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/member.py#L247-L276
func TestWholeTreeMembersRequestDirectPorts(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	subnet := caller.subnet(t)
	flavor := admin.flavor(t, "direct", `{"allow_member_sriov": true}`)
	tree := func(attributes string, direct bool) (int, map[string]any) {
		return caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
			`{"loadbalancer":{"vip_subnet_id":%q%s,"pools":[{"name":"servers","protocol":"HTTP",
			"lb_algorithm":"ROUND_ROBIN","members":[
			{"address":"192.0.2.50","protocol_port":80,"request_sriov":%t}]}]}}`, subnet, attributes, direct))
	}

	plain, answer := tree("", false)
	refused, fault := tree("", true)
	direct, created := tree(fmt.Sprintf(`,"flavor_id":%q`, flavor), true)
	require.Equal(t, http.StatusCreated, direct, "%v", created)
	pool := created["loadbalancer"].(map[string]any)["pools"].([]any)[0].(map[string]any)["id"].(string)
	_, listed := caller.send(t, http.MethodGet, loadBalancerPath+"/pools/"+pool+"/members", "")
	_, balancers := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers", "")

	assert.Equal(t, http.StatusCreated, plain, "%v", answer)
	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, "The load balancer flavor does not allow SR-IOV member ports.", fault["faultstring"])
	assert.Equal(t, "direct", listed["members"].([]any)[0].(map[string]any)["vnic_type"])
	assert.Len(t, balancers["loadbalancers"], 2)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py#L601-L613
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/load_balancer.py#L588-L593
func TestZoneAllowsVIPsOnItsManagementNetwork(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	subnets := map[string]string{"listed": caller.subnet(t), "managed": caller.subnet(t), "other": caller.subnet(t)}
	networks := map[string]any{}
	for name, subnet := range subnets {
		networks[name] = caller.show(t, "/network/v2.0/subnets/"+subnet, "subnet")["network_id"]
	}
	admin.zone(t, "both", fmt.Sprintf(
		`{"valid_vip_networks": [%q], "management_network": %q}`, networks["listed"], networks["managed"]))
	admin.zone(t, "empty", fmt.Sprintf(
		`{"valid_vip_networks": [], "management_network": %q}`, networks["managed"]))
	admin.zone(t, "managed", fmt.Sprintf(`{"management_network": %q}`, networks["managed"]))

	for zone, want := range map[string]map[string]int{
		"both": {
			"listed": http.StatusCreated, "managed": http.StatusCreated, "other": http.StatusBadRequest,
		},
		"empty":   {"managed": http.StatusCreated, "other": http.StatusBadRequest},
		"managed": {"managed": http.StatusCreated, "other": http.StatusCreated},
	} {
		for subnet, status := range want {
			got, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
				`{"loadbalancer":{"vip_subnet_id":%q,"availability_zone":%q}}`, subnets[subnet], zone))

			assert.Equal(t, status, got, "%s in %s: %v", subnet, zone, answer)
		}
	}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/image/drivers/glance_driver.py
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L588-L627
func TestFlavorProfileFindsTaggedImagesOfOtherProjects(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	upload := func(visibility string) {
		status, image := caller.send(t, http.MethodPost, "/image/v2/images", fmt.Sprintf(
			`{"name":%[1]q,"visibility":%[1]q,"tags":["amphora-%[1]s"],"disk_format":"raw","container_format":"bare"}`,
			visibility))
		require.Equal(t, http.StatusCreated, status, "%v", image)
		stored, _, body := request(t, instance, http.MethodPut,
			"/image/v2/images/"+image["id"].(string)+"/file", "amphora", map[string]string{
				"X-Auth-Token": caller.token, "Content-Type": "application/octet-stream",
			})
		require.Equal(t, http.StatusNoContent, stored, "%s", body)
	}

	for visibility, want := range map[string]int{
		"private": http.StatusCreated, "shared": http.StatusCreated, "community": http.StatusInternalServerError,
	} {
		upload(visibility)

		status, answer := admin.send(t, http.MethodPost, loadBalancerPath+"/flavorprofiles", fmt.Sprintf(
			`{"flavorprofile":{"name":"p","provider_name":"amphora","flavor_data":%q}}`,
			fmt.Sprintf(`{"amp_image_tag": "amphora-%s"}`, visibility)))

		assert.Equal(t, want, status, "%s %v", visibility, answer)
	}
}

func TestFlavorChangesAndResetDuringHeldOperations(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	flavor := admin.flavor(t, "small", `{"sriov_vip": true}`)
	flavorPath := loadBalancerPath + "/flavors/" + flavor
	balancer := func(subnet, attributes string) (int, map[string]any) {
		return caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
			`{"loadbalancer":{"vip_subnet_id":%q%s}}`, subnet, attributes))
	}
	control := func(method, path string) {
		status, _, body := request(t, instance, method, path, "", adminHeaders)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	subnet, flavored := caller.subnet(t), fmt.Sprintf(`,"flavor_id":%q`, flavor)

	control(http.MethodPut, loadBalancerControlsPath+"/hold-operations")
	status, created := balancer(subnet, flavored)
	require.Equal(t, http.StatusCreated, status, "%v", created)
	path := loadBalancerPath + "/loadbalancers/" + created["loadbalancer"].(map[string]any)["id"].(string)
	used, _ := admin.send(t, http.MethodDelete, flavorPath, "")
	disabled, _ := admin.send(t, http.MethodPut, flavorPath, `{"flavor":{"enabled":false}}`)
	refused, fault := balancer(subnet, flavored)
	control(http.MethodPut, loadBalancerControlsPath+"/loadbalancers/"+
		created["loadbalancer"].(map[string]any)["id"].(string)+"/complete-operation")
	finished := caller.show(t, path, "loadbalancer")
	removed, _ := caller.send(t, http.MethodDelete, path, "")
	stillUsed, _ := admin.send(t, http.MethodDelete, flavorPath, "")
	control(http.MethodPost, resetControlPath)
	caller, admin = newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	_, flavors := admin.send(t, http.MethodGet, loadBalancerPath+"/flavors", "")
	fresh := caller.balancer(t, caller.subnet(t), "fresh")

	assert.Equal(t, http.StatusConflict, used)
	assert.Equal(t, http.StatusOK, disabled)
	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, "The selected flavor is not allowed in this deployment: "+flavor, fault["faultstring"])
	assert.Equal(t, []any{flavor, "direct", "ACTIVE", "ONLINE"}, []any{
		finished["flavor_id"], finished["vip_vnic_type"],
		finished["provisioning_status"], finished["operating_status"],
	})
	assert.Equal(t, http.StatusNoContent, removed)
	assert.Equal(t, http.StatusConflict, stillUsed)
	assert.Empty(t, flavors["flavors"])
	assert.Equal(t, "ACTIVE", caller.status(t, "loadbalancers", "loadbalancer", fresh["id"].(string)))
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/amphorae/drivers/health/heartbeat_base.py#L388-L600
func TestBackupMembersAndDisabledObjectsInOperatingStatuses(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"name":"http","protocol":"HTTP","protocol_port":80,
		"default_pool":{"name":"servers","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN",
		"healthmonitor":{"type":"TCP","delay":5,"timeout":3,"max_retries":3},"members":[
		{"name":"active","address":"192.0.2.50","protocol_port":80},
		{"name":"backup","address":"192.0.2.51","protocol_port":80,"backup":true}]}}]}}`, caller.subnet(t)))
	first := func(name string) string {
		return created[name].([]any)[0].(map[string]any)["id"].(string)
	}
	paths := map[string]string{
		"loadbalancer": loadBalancerPath + "/loadbalancers/" + created["id"].(string),
		"listener":     loadBalancerPath + "/listeners/" + first("listeners"),
		"pool":         loadBalancerPath + "/pools/" + first("pools"),
	}
	_, listed := caller.send(t, http.MethodGet, paths["pool"]+"/members", "")
	members := map[string]string{}
	for _, item := range listed["members"].([]any) {
		members[item.(map[string]any)["name"].(string)] = item.(map[string]any)["id"].(string)
	}
	paths["member"] = paths["pool"] + "/members/" + members["active"]
	report := func(member, status string) {
		answered, _, body := request(t, instance, http.MethodPut,
			loadBalancerControlsPath+"/members/"+members[member]+"/operating-status",
			fmt.Sprintf(`{"operating_status":%q}`, status), adminHeaders)
		require.Equal(t, http.StatusNoContent, answered, "%s", body)
	}
	enable := func(name string, enabled bool) {
		status, answer := caller.send(t, http.MethodPut, paths[name],
			fmt.Sprintf(`{%q:{"admin_state_up":%t}}`, name, enabled))
		require.Equal(t, http.StatusOK, status, "%v", answer)
	}
	statuses := func() []any {
		found := []any{}
		for _, name := range []string{"loadbalancer", "listener", "pool", "member"} {
			found = append(found, caller.show(t, paths[name], name)["operating_status"])
		}
		return found
	}

	report("active", "ERROR")
	assert.Equal(t, []any{"DEGRADED", "ONLINE", "DEGRADED", "ERROR"}, statuses(), "the backup works")
	report("backup", "ERROR")
	assert.Equal(t, []any{"ERROR", "ONLINE", "ERROR", "ERROR"}, statuses(), "nothing works")
	enable("member", false)
	assert.Equal(t, []any{"ERROR", "ONLINE", "ERROR", "OFFLINE"}, statuses(), "a disabled member")
	enable("pool", false)
	assert.Equal(t, []any{"ONLINE", "ONLINE", "OFFLINE", "OFFLINE"}, statuses(), "a disabled pool")
	enable("pool", true)
	enable("listener", false)
	assert.Equal(t, []any{"ONLINE", "OFFLINE", "OFFLINE", "OFFLINE"}, statuses(), "a disabled listener")
	enable("listener", true)
	enable("loadbalancer", false)
	assert.Equal(t, []any{"OFFLINE", "OFFLINE", "OFFLINE", "OFFLINE"}, statuses(), "a disabled load balancer")
	enable("loadbalancer", true)
	report("backup", "ONLINE")
	assert.Equal(t, []any{"ONLINE", "ONLINE", "ONLINE", "OFFLINE"}, statuses(), "only the backup")
}
