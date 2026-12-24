package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxRequestTime is above what the requests below take with the race detector,
// which slows the largest to about nine seconds, and far below what that one
// took while its cost grew with the square of its size: over 100 seconds.
const maxRequestTime = 30 * time.Second

func timedRequest(
	t *testing.T, instance *httptest.Server, method, path, body string, headers map[string]string,
) (int, []byte) {
	t.Helper()
	started := time.Now()
	status, _, data := request(t, instance, method, path, body, headers)
	assert.Less(t, time.Since(started), maxRequestTime, "%s %.80s", method, path)
	return status, data
}

func repeated(count int, separator string, item func(int) string) string {
	items := make([]string, count)
	for i := range items {
		items[i] = item(i)
	}
	return strings.Join(items, separator)
}

func TestImagePatchWithManyOperationsStaysFastWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	headers := map[string]string{"X-Auth-Token": token, "Content-Type": "application/json"}
	status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"name":"many","kept":"1"}`, headers)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var image map[string]any
	require.NoError(t, json.Unmarshal(body, &image))
	path := imagesPath + "/" + image["id"].(string)
	headers["Content-Type"] = "application/openstack-images-v2.1-json-patch"
	const properties = 100_000

	added := repeated(properties, ",", func(i int) string {
		return fmt.Sprintf(`{"op":"add","path":"/k%d","value":"v"}`, i)
	})
	refused, data := timedRequest(t, instance, http.MethodPatch, path, "["+added+"]", headers)
	_, _, unchanged := request(t, instance, http.MethodGet, path, "", headers)
	removed := repeated(properties, ",", func(i int) string {
		return fmt.Sprintf(`{"op":"remove","path":"/k%d"}`, i)
	})
	accepted, changed := timedRequest(t, instance, http.MethodPatch, path, "["+added+","+removed+"]", headers)

	assert.Equal(t, http.StatusRequestEntityTooLarge, refused, "%s", data)
	assert.Contains(t, string(data), "Attempted: 100001, Maximum: 128")
	assert.JSONEq(t, string(body), string(unchanged))
	assert.Equal(t, http.StatusOK, accepted, "%.300s", changed)
	var patched map[string]any
	require.NoError(t, json.Unmarshal(changed, &patched))
	assert.Equal(t, "1", patched["kept"])
	assert.Len(t, patched, len(image))
}

func TestImageCreateWithManyPropertiesStaysFastWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"X-Auth-Token": authenticate(t, instance).Token(), "Content-Type": "application/json"}

	status, data := timedRequest(t, instance, http.MethodPost, imagesPath, "{"+repeated(200_000, ",", func(i int) string {
		return fmt.Sprintf(`"k%d":"v"`, i)
	})+"}", headers)

	assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%.300s", data)
	assert.Contains(t, string(data), "Attempted: 200000, Maximum: 128")
}

func TestServerNamePatternsHaveALimitedSizeWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	list := func(query string) (int, []byte) {
		status, _, body := computeVersionCall(t, instance, token, "2.1", http.MethodGet, "/servers?"+query, "")
		return status, body
	}
	pattern := strings.Repeat("(a?){1000}", 10)

	allowed, _ := list("name=" + strings.Repeat("(a?)", 1000))
	for _, field := range []string{"name", "display_name", "reservation_id"} {
		status, body := list(field + "=" + pattern)

		assert.Equal(t, http.StatusBadRequest, status, field)
		assert.Contains(t, string(body), fmt.Sprintf(
			"Invalid input for query parameters %s. Value: %s. '%s' is not a 'regex'", field, pattern, pattern))
	}
	tags, body := list("tags-any=" + strings.Repeat("a", 20_000))

	assert.Equal(t, http.StatusOK, allowed)
	assert.Equal(t, http.StatusOK, tags, "%.300s", body)
}

func TestDNSWildcardFiltersStayFastWire(t *testing.T) {
	member := newDNSWire(t)
	zone := "/zones/" + member.createZone("example.com.")
	for i := range 100 {
		member.send(http.MethodPost, zone+"/recordsets", fmt.Sprintf(
			`{"name":"r%d.example.com.","type":"A","records":["192.0.2.1"]}`, i), http.StatusAccepted)
	}
	names := func(filter string) []any {
		status, data := timedRequest(t, member.instance, http.MethodGet, dnsPath+zone+"/recordsets?name="+filter, "",
			map[string]string{"X-Auth-Token": member.token})
		require.Equal(t, http.StatusOK, status)
		var page map[string]any
		require.NoError(t, json.Unmarshal(data, &page))
		return page["recordsets"].([]any)
	}

	assert.Empty(t, names(strings.Repeat("*a", 400_000)))
	assert.Len(t, names("R1*.example.com."), 11)
	assert.Len(t, names("r99"+strings.Repeat("*", 400_000)), 1)
}

func TestLoadBalancerTreesStayFastWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	headers := map[string]string{"X-Auth-Token": caller.token}
	const pools = 1200

	status, data := timedRequest(t, instance, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"pools":[%s]}}`, subnetID, repeated(pools, ",", func(i int) string {
			return fmt.Sprintf(`{"name":"p%d","protocol":"TCP","lb_algorithm":"ROUND_ROBIN"}`, i)
		})), headers)
	require.Equal(t, http.StatusCreated, status, "%.300s", data)
	var created map[string]map[string]any
	require.NoError(t, json.Unmarshal(data, &created))
	pool := created["loadbalancer"]["pools"].([]any)[0].(map[string]any)["id"].(string)
	members := loadBalancerPath + "/pools/" + pool + "/members"
	batch := func(subnet, count int) string {
		return `{"members":[` + repeated(count, ",", func(i int) string {
			return fmt.Sprintf(`{"address":"10.%d.%d.%d","protocol_port":80}`, subnet, i/256, i%256)
		}) + `]}`
	}
	for subnet := range 4 {
		status, data = timedRequest(t, instance, http.MethodPut, members+"?additive_only=true", batch(subnet, 2000), headers)
		require.Equal(t, http.StatusAccepted, status, "%s", data)
	}

	sorted, first := timedRequest(t, instance, http.MethodGet,
		members+"?limit=1&sort=weight:desc,address:desc,"+strings.Repeat("weight:asc,", 20_000)+"address:asc", "", headers)
	replaced, data := timedRequest(t, instance, http.MethodPut, members, batch(1, 2), headers)
	_, left := caller.send(t, http.MethodGet, members+"?sort=address", "")

	assert.Equal(t, http.StatusOK, sorted, "%.300s", first)
	assert.Contains(t, string(first), `"address":"10.3.7.99"`)
	assert.Equal(t, http.StatusAccepted, replaced, "%s", data)
	addresses := []any{}
	for _, member := range left["members"].([]any) {
		addresses = append(addresses, member.(map[string]any)["address"])
	}
	assert.Equal(t, []any{"10.1.0.0", "10.1.0.1"}, addresses)
}

func TestLoadBalancerPoolReportsRedirectingListenersWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	listener := func(port int) string {
		return fmt.Sprintf(`{"protocol":"HTTP","protocol_port":%d,"l7policies":[{"action":"REDIRECT_TO_POOL",`+
			`"redirect_pool":{"name":"web"},"rules":[{"type":"PATH","compare_type":"EQUAL_TO","value":"/"}]}]}`, port)
	}
	tree := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"pools":[{"name":"web","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}],`+
			`"listeners":[%s,%s]}}`, caller.subnet(t), listener(80), listener(81)))
	pool := loadBalancerPath + "/pools/" + tree["pools"].([]any)[0].(map[string]any)["id"].(string)
	first, second := tree["listeners"].([]any)[0].(map[string]any), tree["listeners"].([]any)[1].(map[string]any)
	policy := loadBalancerPath + "/l7policies/" + first["l7policies"].([]any)[0].(map[string]any)["id"].(string)
	listeners := func() []any { return caller.show(t, pool, "pool")["listeners"].([]any) }

	redirected := listeners()
	status, answer := caller.send(t, http.MethodPut, policy, `{"l7policy":{"action":"REJECT"}}`)
	require.Equal(t, http.StatusOK, status, "%v", answer)
	rejected := listeners()

	assert.Equal(t, []any{map[string]any{"id": first["id"]}, map[string]any{"id": second["id"]}}, redirected)
	assert.Equal(t, []any{map[string]any{"id": second["id"]}}, rejected)
}

func TestNetworkTagFiltersStayFastWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	wanted := repeated(120_000, ",", func(i int) string { return fmt.Sprintf("%x", i) })
	for filter, status := range map[string]int{"tags": 200, "tags-any": 200, "not-tags": 200, "not-tags-any": 200} {
		answered, data := timedRequest(t, instance, http.MethodGet, "/network/v2.0/networks?"+filter+"="+wanted, "", headers)

		assert.Equal(t, status, answered, "%s: %.300s", filter, data)
		assert.Equal(t, strings.HasPrefix(filter, "not-"), strings.Contains(string(data), `"id"`), filter)
	}
}
