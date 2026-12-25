package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/common/pagination.py#L117-L118
func TestLoadBalancerListContinuesAfterAForeignMarkerWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	createControlFixture(t, instance, secondFixtureBody)
	owner := newLoadBalancerCaller(t, instance)
	token, _ := issueToken(t, instance, passwordRequest(secondUsername, secondPassword, secondProjectName))
	stranger := loadBalancerCaller{instance: instance, token: token}
	subnetID := owner.subnet(t)
	first := owner.balancer(t, subnetID, "a")["id"].(string)
	owner.balancer(t, subnetID, "c")
	foreign := stranger.balancer(t, stranger.subnet(t), "b")["id"].(string)
	addMember := func(poolID, name, address string) string {
		return owner.create(t, loadBalancerPath+"/pools/"+poolID+"/members", "member", fmt.Sprintf(
			`{"member":{"name":%q,"address":%q,"protocol_port":80}}`, name, address))["id"].(string)
	}
	pool, otherPool := owner.pool(t, first), owner.pool(t, first)
	addMember(pool, "a", "192.0.2.10")
	addMember(pool, "c", "192.0.2.11")
	otherMember := addMember(otherPool, "b", "192.0.2.12")

	balancerStatus, balancers := owner.send(t, http.MethodGet,
		loadBalancerPath+"/loadbalancers?sort=name&marker="+foreign, "")
	memberStatus, members := owner.send(t, http.MethodGet,
		loadBalancerPath+"/pools/"+pool+"/members?sort=name&marker="+otherMember, "")

	require.Equal(t, http.StatusOK, balancerStatus, "%v", balancers)
	assert.Equal(t, []string{"c"}, namesInBody(t, balancers["loadbalancers"]))
	require.Equal(t, http.StatusOK, memberStatus, "%v", members)
	assert.Equal(t, []string{"c"}, namesInBody(t, members["members"]))
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2963-L3019
func TestVolumeGroupListContinuesAfterAFilteredMarkerWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	typeID := wire.groupType(t, "ordinary")
	ids := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		ids[name] = createdResourceID(t, "group", wire.member(t, http.MethodPost, "/groups", fmt.Sprintf(
			`{"group":{"name":%q,"group_type":%q,"volume_types":["__DEFAULT__"]}}`, name, typeID),
			http.StatusAccepted))
	}
	after := func(filter string) []string {
		var listed map[string]any
		require.NoError(t, json.Unmarshal(wire.member(t, http.MethodGet,
			"/groups?sort_key=name&sort_dir=asc&marker="+ids["b"]+"&name="+filter, "", http.StatusOK), &listed))
		return namesInBody(t, listed["groups"])
	}

	earlier, later := after("a"), after("c")

	assert.Empty(t, earlier)
	assert.Equal(t, []string{"c"}, later)
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L283-L310
func TestImageAdministratorContinuesAfterADeletedMarkerWire(t *testing.T) {
	instance := startServer(t, "")
	member := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	admin := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	ids := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		ids[name] = createWireImage(t, instance, member, `{"name":"`+name+`","tags":["page"]}`)
	}
	deleted, _, _ := request(t, instance, http.MethodDelete, imagesPath+"/"+ids["b"], "", member)
	require.Equal(t, http.StatusNoContent, deleted)
	next := imagesPath + "?tag=page&sort=name:asc&marker=" + ids["b"]

	status, _, body := request(t, instance, http.MethodGet, next, "", admin)
	refused, _, _ := request(t, instance, http.MethodGet, next, "", member)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed map[string]any
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, []string{"c"}, namesInBody(t, listed["images"]))
	assert.Equal(t, http.StatusBadRequest, refused)
}
