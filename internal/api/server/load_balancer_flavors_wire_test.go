package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadBalancerAvailabilityZones(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	const zones, profiles = loadBalancerPath + "/availabilityzones", loadBalancerPath + "/availabilityzoneprofiles"

	profile := admin.create(t, profiles, "availability_zone_profile", `{"availability_zone_profile":{`+
		`"name":"edge","provider_name":"amphora","availability_zone_data":"{\"compute_zone\": \"nova\"}"}}`)
	zone := admin.create(t, zones, "availability_zone", fmt.Sprintf(
		`{"availability_zone":{"name":"edge/one two","availability_zone_profile_id":%q}}`, profile["id"]))
	shown := caller.show(t, zones+"/edge%2Fone%20two", "availability_zone")
	_, listed := caller.send(t, http.MethodGet, zones+"?fields=name", "")
	_, listedProfiles := admin.send(t, http.MethodGet, profiles+"?limit=1", "")
	hidden, _ := caller.send(t, http.MethodGet, profiles, "")
	renamed, answer := admin.send(t, http.MethodPut, zones+"/edge%2Fone%20two", `{"availability_zone":{"name":"b"}}`)
	balancer := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"availability_zone":"edge/one two"}}`, caller.subnet(t)))
	inUse, _ := admin.send(t, http.MethodDelete, zones+"/edge%2Fone%20two", "")

	assert.Equal(t, map[string]any{
		"name": "edge/one two", "description": "", "enabled": true, "availability_zone_profile_id": profile["id"],
	}, zone)
	assert.Equal(t, zone, shown)
	assert.Equal(t, []any{map[string]any{"name": "edge/one two"}}, listed["availability_zones"])
	assert.Contains(t, listed, "availability_zones_links")
	assert.Equal(t, []any{profile}, listedProfiles["availability_zone_profiles"])
	assert.Contains(t, listedProfiles, "availability_zone_profile_links")
	assert.Equal(t, http.StatusForbidden, hidden)
	assert.Equal(t, http.StatusBadRequest, renamed, "%v", answer)
	assert.Equal(t, "edge/one two", balancer["availability_zone"])
	assert.Equal(t, http.StatusConflict, inUse)
}

func TestFlavorProfilesLookUpTheCloud(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	_, listed := caller.send(t, http.MethodGet, "/compute/v2.1/flavors", "")
	known := listed["flavors"].([]any)[0].(map[string]any)["id"].(string)
	create := func(data string) (int, map[string]any) {
		return admin.send(t, http.MethodPost, loadBalancerPath+"/flavorprofiles", fmt.Sprintf(
			`{"flavorprofile":{"name":"p","provider_name":"amphora","flavor_data":%q}}`, data))
	}

	accepted, answer := create(fmt.Sprintf(`{"compute_flavor":%q}`, known))
	missing, fault := create(`{"compute_flavor":"none"}`)
	untagged, _ := create(`{"amp_image_tag":"no-such-tag"}`)
	unsupported, _ := create(`{"size":1}`)
	_, filtered := admin.send(t, http.MethodGet,
		loadBalancerPath+"/providers/amphora/availability_zone_capabilities?name=compute_zone&fields=name", "")

	require.Equal(t, http.StatusCreated, accepted, "%v", answer)
	assert.Equal(t, http.StatusInternalServerError, missing)
	assert.Equal(t, "Provider 'amphora' reports error: Nova flavor none not found.", fault["faultstring"])
	assert.Equal(t, http.StatusInternalServerError, untagged)
	assert.Equal(t, http.StatusNotImplemented, unsupported)
	assert.Equal(t, []any{map[string]any{"name": "compute_zone"}}, filtered["availability_zone_capabilities"])
}

func TestL7PolicyRequestEdges(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")
	listenerID := caller.listener(t, balancer["id"].(string), 80)
	policy := caller.l7Policy(t, listenerID, `"action":"REJECT"`)
	rules := ""
	for i := range 51 {
		if i > 0 {
			rules += ","
		}
		rules += `{"type":"PATH","compare_type":"EQUAL_TO","value":"/"}`
	}

	crowded, _ := caller.send(t, http.MethodPost, loadBalancerPath+"/l7policies", fmt.Sprintf(
		`{"l7policy":{"listener_id":%q,"action":"REJECT","rules":[%s]}}`, listenerID, rules))
	null, updated := caller.send(t, http.MethodPut, loadBalancerPath+"/l7policies/"+policy["id"].(string),
		`{"l7policy":{"position":null}}`)
	empty, _ := caller.send(t, http.MethodPut, loadBalancerPath+"/l7policies/"+policy["id"].(string),
		`{"l7policy":{}}`)

	assert.Equal(t, http.StatusConflict, crowded)
	require.Equal(t, http.StatusOK, null, "%v", updated)
	assert.EqualValues(t, 1, updated["l7policy"].(map[string]any)["position"])
	assert.Equal(t, http.StatusBadRequest, empty)
}
