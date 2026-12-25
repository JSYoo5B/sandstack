package server_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// costGrowth is how many times larger the second request of a cost check is.
	costGrowth = 8
	// maxCostGrowth separates costs that grow with the size of a request, which
	// come to about 8 times, from those that grow with its square, which come to
	// 30 to 60 times at the sizes used here.
	maxCostGrowth = 20
)

// assertCostFollowsSize sends a request of the given size and one that is
// costGrowth times as large, and compares the CPU time that the process spends
// on them. Tests that use it must not run in parallel with others. The function
// prepares a request of a size and returns the call that sends it.
func assertCostFollowsSize(t *testing.T, size int, prepare func(size int) func()) {
	t.Helper()
	cost := func(size, attempts int) time.Duration {
		least := time.Duration(math.MaxInt64)
		for range attempts {
			send := prepare(size)
			runtime.GC()
			collection := debug.SetGCPercent(-1)
			started := processTime(t)
			send()
			least = min(least, processTime(t)-started)
			debug.SetGCPercent(collection)
		}
		return least
	}

	small := cost(size, 3)
	large := cost(costGrowth*size, 1)
	if large >= maxCostGrowth*small {
		large = min(large, cost(costGrowth*size, 2))
	}

	assert.Less(t, large, maxCostGrowth*small, "%d times the size of %v", costGrowth, small)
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
	added := func(count int) string {
		return repeated(count, ",", func(i int) string {
			return fmt.Sprintf(`{"op":"add","path":"/k%d","value":"v"}`, i)
		})
	}
	removed := func(count int) string {
		return repeated(count, ",", func(i int) string { return fmt.Sprintf(`{"op":"remove","path":"/k%d"}`, i) })
	}

	assertCostFollowsSize(t, 2000, func(count int) func() {
		operations := "[" + added(count) + "]"
		return func() {
			status, _, data := request(t, instance, http.MethodPatch, path, operations, headers)

			assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", data)
			assert.Contains(t, string(data), fmt.Sprintf("Attempted: %d, Maximum: 128", count+1))
		}
	})
	_, _, unchanged := request(t, instance, http.MethodGet, path, "", headers)
	assert.JSONEq(t, string(body), string(unchanged))

	assertCostFollowsSize(t, 1000, func(count int) func() {
		operations := "[" + added(count) + "," + removed(count) + "]"
		return func() {
			status, _, data := request(t, instance, http.MethodPatch, path, operations, headers)

			require.Equal(t, http.StatusOK, status, "%.300s", data)
			var patched map[string]any
			require.NoError(t, json.Unmarshal(data, &patched))
			assert.Equal(t, "1", patched["kept"])
			assert.Len(t, patched, len(image))
		}
	})
}

func TestImageCreateWithManyPropertiesStaysFastWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"X-Auth-Token": authenticate(t, instance).Token(), "Content-Type": "application/json"}

	assertCostFollowsSize(t, 5000, func(count int) func() {
		body := "{" + repeated(count, ",", func(i int) string { return fmt.Sprintf(`"k%d":"v"`, i) }) + "}"
		return func() {
			status, _, data := request(t, instance, http.MethodPost, imagesPath, body, headers)

			assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%.300s", data)
			assert.Contains(t, string(data), fmt.Sprintf("Attempted: %d, Maximum: 128", count))
		}
	})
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

// The filter is matched against every record set, so both grow here.
func TestDNSWildcardFiltersStayFastWire(t *testing.T) {
	member := newDNSWire(t)
	zones := map[int]string{}
	const size = 20
	for _, count := range []int{size, costGrowth * size} {
		name := fmt.Sprintf("n%d.example.com.", count)
		zones[count] = "/zones/" + member.createZone(name)
		for i := range count {
			member.send(http.MethodPost, zones[count]+"/recordsets", fmt.Sprintf(
				`{"name":"r%d.%s","type":"A","records":["192.0.2.1"]}`, i, name), http.StatusAccepted)
		}
	}
	names := func(count int, filter string) []any {
		page, _ := member.send(http.MethodGet, zones[count]+"/recordsets?name="+filter, "", http.StatusOK)
		return page["recordsets"].([]any)
	}

	for repeatedPart, given := range map[string]struct {
		start   string
		matches int
	}{"*a": {"", 0}, "*": {"r19", 1}} {
		assertCostFollowsSize(t, size, func(count int) func() {
			filter := given.start + strings.Repeat(repeatedPart, 100*count)
			return func() { assert.Len(t, names(count, filter), given.matches, repeatedPart) }
		})
	}
	assert.Len(t, names(size, "R1*.n20.example.com."), 11)
}

func TestLoadBalancerTreesStayFastWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	newMembers := func() string {
		tree := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
			`{"loadbalancer":{"vip_subnet_id":%q,"pools":[{"name":"p","protocol":"TCP","lb_algorithm":"ROUND_ROBIN"}]}}`,
			subnetID))
		return loadBalancerPath + "/pools/" + tree["pools"].([]any)[0].(map[string]any)["id"].(string) + "/members"
	}
	batch := func(subnet, count int) string {
		return `{"members":[` + repeated(count, ",", func(i int) string {
			return fmt.Sprintf(`{"address":"10.%d.%d.%d","protocol_port":80}`, subnet, i/256, i%256)
		}) + `]}`
	}
	replace := func(members, body string) {
		status, answer := caller.send(t, http.MethodPut, members, body)
		require.Equal(t, http.StatusAccepted, status, "%v", answer)
	}

	assertCostFollowsSize(t, 250, func(count int) func() {
		members, body := newMembers(), batch(1, count)
		return func() { replace(members, body) }
	})

	// Every comparison of two members can read every sort key, so both grow.
	const size = 200
	sorted := map[int]string{}
	last := map[int]string{size: "10.1.0.99", costGrowth * size: "10.1.6.9"}
	for _, count := range []int{size, costGrowth * size} {
		sorted[count] = newMembers()
		replace(sorted[count], batch(1, count))
	}
	assertCostFollowsSize(t, size, func(count int) func() {
		path := sorted[count] + "?limit=1&sort=" + strings.Repeat("weight:asc,", 10*count) +
			"address:desc,address:asc"
		return func() {
			status, page := caller.send(t, http.MethodGet, path, "")

			require.Equal(t, http.StatusOK, status, "%v", page)
			assert.Equal(t, last[count], page["members"].([]any)[0].(map[string]any)["address"])
		}
	})

	replace(sorted[size], batch(2, 2))
	_, left := caller.send(t, http.MethodGet, sorted[size]+"?sort=address", "")
	addresses := []any{}
	for _, member := range left["members"].([]any) {
		addresses = append(addresses, member.(map[string]any)["address"])
	}
	assert.Equal(t, []any{"10.2.0.0", "10.2.0.1"}, addresses)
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
	for _, filter := range []string{"tags", "tags-any", "not-tags", "not-tags-any"} {
		assertCostFollowsSize(t, 4000, func(count int) func() {
			path := "/network/v2.0/networks?" + filter + "=" +
				repeated(count, ",", func(i int) string { return fmt.Sprintf("%x", i) })
			return func() {
				status, _, data := request(t, instance, http.MethodGet, path, "", headers)

				assert.Equal(t, http.StatusOK, status, "%s: %.300s", filter, data)
				assert.Equal(t, strings.HasPrefix(filter, "not-"), strings.Contains(string(data), `"id"`), filter)
			}
		})
	}
}
