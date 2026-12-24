package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Block Storage paths name the project, which tenant.send fills in.
const (
	workNetworkPath = networkPath + "/v2.0"
	workVolumePath  = volumePath + "/{project}"
	hostProvider    = "/placement/resource_providers/5f2e9a77-3c1d-4b8e-a0f4-6d7c8e9b1a2f"
)

// workload sends requests from many goroutines and keeps what no client may
// see: a transport error, which a handler's panic causes, and a 5xx answer.
type workload struct {
	instance *httptest.Server
	client   *http.Client
	mu       sync.Mutex
	failures []string
	answers  map[string]int
}

func newWorkload(t *testing.T, instance *httptest.Server) *workload {
	t.Helper()
	transport := &http.Transport{MaxIdleConnsPerHost: 64}
	t.Cleanup(transport.CloseIdleConnections)
	return &workload{
		instance: instance, answers: map[string]int{},
		client: &http.Client{Transport: transport, Timeout: time.Minute},
	}
}

func (w *workload) call(token, method, path, body string) (int, http.Header, map[string]any) {
	req, err := http.NewRequest(method, w.instance.URL+path, strings.NewReader(body))
	if err != nil {
		w.fail("%s %s: %v", method, path, err)
		return 0, nil, nil
	}
	req.Header.Set("X-Auth-Token", token)
	req.Header.Set("OpenStack-API-Version", "volume 3.42, compute 2.60, placement 1.39")
	req.Header.Set("X-OpenStack-Ironic-API-Version", "latest")
	if strings.HasPrefix(path, "/_sandstack/") {
		req.Header.Set("X-SandStack-Admin-Token", adminToken)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := w.client.Do(req)
	if err != nil {
		w.fail("%s %s: %v", method, path, err)
		return 0, nil, nil
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode >= http.StatusInternalServerError {
		w.fail("%s %s: %d %s %v", method, path, response.StatusCode, data, err)
	}
	w.mu.Lock()
	w.answers[fmt.Sprintf("%s %s %d", method, pathShape(path), response.StatusCode)]++
	w.mu.Unlock()
	var document map[string]any
	_ = json.Unmarshal(data, &document)
	return response.StatusCode, response.Header, document
}

func pathShape(path string) string {
	parts := strings.Split(strings.SplitN(path, "?", 2)[0], "/")
	for i, part := range parts {
		if len(part) >= 32 || (part != "" && strings.Trim(part, "0123456789") == "") {
			parts[i] = "*"
		}
	}
	return strings.Join(parts, "/")
}

func (w *workload) fail(format string, arguments ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failures = append(w.failures, fmt.Sprintf(format, arguments...))
}

func (w *workload) control(method, path string) int {
	status, _, _ := w.call("", method, "/_sandstack"+path, "")
	return status
}

// tenant is one project's client. It signs in again after a reset.
type tenant struct {
	*workload
	project string
	login   func() string
	token   atomic.Value
}

func (w *workload) tenant(project string, login func() string) *tenant {
	client := &tenant{workload: w, project: project, login: login}
	client.token.Store(login())
	return client
}

func (c *tenant) send(method, path, body string) (int, map[string]any) {
	status, _, document := c.call(
		c.token.Load().(string), method, strings.ReplaceAll(path, "{project}", c.project), body)
	if status == http.StatusUnauthorized {
		c.token.Store(c.login())
	}
	return status, document
}

func (c *tenant) create(path, body, member string) string {
	_, document := c.send(http.MethodPost, path, body)
	if member != "" {
		document, _ = document[member].(map[string]any)
	}
	id, _ := document["id"].(string)
	return id
}

func (c *tenant) list(path, collection string) []map[string]any {
	_, document := c.send(http.MethodGet, path, "")
	items, _ := document[collection].([]any)
	resources := make([]map[string]any, 0, len(items))
	for _, item := range items {
		resources = append(resources, item.(map[string]any))
	}
	return resources
}

func (c *tenant) network(cidr string) (networkID, subnetID string) {
	networkID = c.create(workNetworkPath+"/networks", `{"network":{"name":"shared-work"}}`, "network")
	subnetID = c.create(workNetworkPath+"/subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":%q}}`, networkID, cidr), "subnet")
	router := c.create(workNetworkPath+"/routers", fmt.Sprintf(
		`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), "router")
	c.send(http.MethodPut, workNetworkPath+"/routers/"+router+"/add_router_interface",
		fmt.Sprintf(`{"subnet_id":%q}`, subnetID))
	return networkID, subnetID
}

// build links one resource of every service and takes them apart in any order,
// while others may already have deleted some of them.
func (c *tenant) build(random *rand.Rand, networkID, subnetID string) {
	port := c.create(workNetworkPath+"/ports", fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID), "port")
	volume := c.create(workVolumePath+"/volumes",
		fmt.Sprintf(`{"volume":{"size":1,"imageRef":%q}}`, fixtureImageID), "volume")
	data := c.create(workVolumePath+"/volumes", `{"volume":{"size":1}}`, "volume")
	c.control(http.MethodPut, "/volume/volumes/"+volume+"/complete-create")
	c.control(http.MethodPut, "/volume/volumes/"+data+"/complete-create")
	server := c.create(computePath+"/servers", fmt.Sprintf(
		`{"server":{"name":"web","flavorRef":"1","networks":[{"port":%q}],"block_device_mapping_v2":[`+
			`{"uuid":%q,"source_type":"volume","destination_type":"volume","boot_index":0}]}}`, port, volume), "server")
	balancer := c.create(loadBalancerPath+"/loadbalancers", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"TCP","protocol_port":80,"default_pool":`+
			`{"name":"web","protocol":"TCP","lb_algorithm":"ROUND_ROBIN","members":[`+
			`{"address":"10.9.0.9","protocol_port":80,"subnet_id":%q}]}}]}}`, subnetID, subnetID), "loadbalancer")
	address := c.create(workNetworkPath+"/floatingips", fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q,"port_id":%q}}`, externalNetworkID, port), "floatingip")
	c.send(http.MethodPatch, dnsPath+"/reverse/floatingips/RegionOne:"+address, `{"ptrdname":"web.example."}`)
	name := fmt.Sprintf("z%d.example.", random.Int63())
	zone := c.create(dnsPath+"/zones", fmt.Sprintf(`{"name":%q,"email":"a@example.com"}`, name), "")
	c.create(dnsPath+"/zones/"+zone+"/recordsets",
		fmt.Sprintf(`{"name":%q,"type":"A","records":["192.0.2.1"]}`, "www."+name), "")
	_, secret := c.send(
		http.MethodPost, keyManagerPath+"/secrets", `{"payload":"made-up","payload_content_type":"text/plain"}`)
	c.send(http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
		`{"listener":{"protocol":"TERMINATED_HTTPS","protocol_port":443,"loadbalancer_id":%q,`+
			`"default_tls_container_ref":%q}}`, balancer, secret["secret_ref"]))
	c.send(http.MethodPost, keyManagerPath+"/orders",
		`{"type":"key","meta":{"algorithm":"aes","bit_length":256,"mode":"cbc"}}`)
	c.send(http.MethodPost, keyManagerPath+"/orders",
		`{"type":"asymmetric","meta":{"algorithm":"rsa","bit_length":4096}}`)
	c.send(http.MethodPost, computePath+"/servers/"+server+"/os-volume_attachments",
		fmt.Sprintf(`{"volumeAttachment":{"volumeId":%q}}`, data))

	steps := []func(){
		func() {
			c.act(server, `{"resize":{"flavorRef":"2"}}`)
			c.act(server, []string{`{"confirmResize":null}`, `{"revertResize":null}`}[random.Intn(2)])
		},
		func() {
			c.act(server, `{"shelve":null}`)
			if random.Intn(2) == 0 {
				c.act(server, `{"unshelve":null}`)
			}
		},
		func() { c.act(server, `{"createImage":{"name":"copy"}}`) },
		func() { c.act(server, `{"reboot":{"type":"HARD"}}`) },
		func() {
			c.send(http.MethodPost, workVolumePath+"/volumes/"+data+"/action", `{"os-extend":{"new_size":2}}`)
			c.control(http.MethodPut, "/volume/volumes/"+data+"/complete-extend")
		},
		func() {
			c.send(http.MethodDelete, computePath+"/servers/"+server+"/os-volume_attachments/"+data, "")
		},
		func() {
			c.send(http.MethodPut, loadBalancerPath+"/loadbalancers/"+balancer, `{"loadbalancer":{"name":"new"}}`)
		},
		func() { c.send(http.MethodPatch, dnsPath+"/zones/"+zone, `{"ttl":600}`) },
	}
	random.Shuffle(len(steps), func(i, j int) { steps[i], steps[j] = steps[j], steps[i] })
	for _, step := range steps {
		step()
	}
	paths := []string{
		workNetworkPath + "/ports/" + port, computePath + "/servers/" + server, workVolumePath + "/volumes/" + volume,
		workVolumePath + "/volumes/" + data, loadBalancerPath + "/loadbalancers/" + balancer + "?cascade=true",
		workNetworkPath + "/floatingips/" + address, dnsPath + "/zones/" + zone,
	}
	random.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
	for _, path := range paths[:random.Intn(len(paths)+1)] {
		c.send(http.MethodDelete, path, "")
	}
}

func (c *tenant) act(server, action string) {
	c.send(http.MethodPost, computePath+"/servers/"+server+"/action", action)
}

var workCollections = []struct{ path, name string }{
	{loadBalancerPath + "/loadbalancers", "loadbalancers"},
	{computePath + "/servers/detail", "servers"},
	{workVolumePath + "/snapshots/detail", "snapshots"},
	{workVolumePath + "/volumes/detail", "volumes"},
	{workNetworkPath + "/ports", "ports"},
	{workNetworkPath + "/floatingips", "floatingips"},
	{dnsPath + "/zones", "zones"},
	{keyManagerPath + "/secrets", "secrets"},
	{keyManagerPath + "/orders", "orders"},
	{"/image/v2/images", "images"},
}

// disturb lists everything and deletes something that another goroutine uses.
func (c *tenant) disturb(random *rand.Rand) {
	for _, collection := range workCollections {
		listed := c.list(collection.path, collection.name)
		if len(listed) == 0 || random.Intn(6) > 0 {
			continue
		}
		id := identifier(listed[random.Intn(len(listed))])
		if id == "" || id == fixtureServerID || id == fixtureVolumeID || id == fixtureImageID {
			continue
		}
		c.send(http.MethodDelete, strings.TrimSuffix(collection.path, "/detail")+"/"+id, "")
	}
}

var workHolds = []string{
	"/compute/hold-builds", "/compute/hold-actions", "/compute/hold-images",
	"/load-balancer/hold-operations", "/dns/hold-changes", "/key-manager/hold-orders",
	"/bare-metal/hold-operations",
}

// finish completes or fails whatever is held at this moment.
func finish(admin *tenant, random *rand.Rand) {
	outcome := func(complete, fail string) string {
		if random != nil && random.Intn(4) == 0 {
			return fail
		}
		return complete
	}
	for _, server := range admin.list(computePath+"/servers/detail?all_tenants=1", "servers") {
		prefix := "/compute/servers/" + server["id"].(string)
		admin.control(http.MethodPut, prefix+"/complete-create")
		admin.control(http.MethodPut, prefix+outcome("/complete-action", "/fail-action"))
		admin.control(http.MethodPut, prefix+"/complete-image")
	}
	for _, volume := range admin.list(workVolumePath+"/volumes/detail?all_tenants=1", "volumes") {
		admin.control(http.MethodPut, "/volume/volumes/"+volume["id"].(string)+"/complete-create")
		admin.control(http.MethodPut, "/volume/volumes/"+volume["id"].(string)+"/complete-extend")
	}
	for _, snapshot := range admin.list(workVolumePath+"/snapshots/detail?all_tenants=1", "snapshots") {
		admin.control(http.MethodPut, "/volume/snapshots/"+snapshot["id"].(string)+"/complete-create")
	}
	for _, balancer := range admin.list(loadBalancerPath+"/loadbalancers", "loadbalancers") {
		id := balancer["id"].(string)
		if random != nil && random.Intn(4) == 0 {
			admin.send(http.MethodPut, loadBalancerPath+"/loadbalancers/"+id+"/failover", "")
		}
		admin.control(http.MethodPut, "/load-balancer/loadbalancers/"+id+outcome("/complete-operation", "/fail-operation"))
	}
}

// changeHost changes what Compute reports to Placement, and an allocation of a
// consumer that Compute does not know.
func changeHost(admin *tenant, random *rand.Rand) {
	_, created := admin.send(http.MethodPost, computePath+"/os-aggregates",
		fmt.Sprintf(`{"aggregate":{"name":"a%d"}}`, random.Int63()))
	aggregate, _ := created["aggregate"].(map[string]any)
	path := fmt.Sprintf("%s/os-aggregates/%v", computePath, aggregate["id"])
	admin.send(http.MethodPost, path+"/action", `{"add_host":{"host":"sandstack"}}`)
	for _, read := range []string{
		hostProvider + "/aggregates", hostProvider + "/usages", hostProvider + "/allocations",
		"/placement/allocation_candidates?resources=VCPU:1",
	} {
		admin.send(http.MethodGet, read, "")
	}
	consumer := fmt.Sprintf("/placement/allocations/00000000-0000-4000-8000-%012d", random.Intn(4))
	admin.send(http.MethodPut, consumer, fmt.Sprintf(`{"allocations":{%q:{"resources":{"VCPU":1}}},`+
		`"project_id":"p","user_id":"u","consumer_generation":null,"consumer_type":"TEST"}`,
		strings.TrimPrefix(hostProvider, "/placement/resource_providers/")))
	admin.send(http.MethodPost, path+"/action", `{"remove_host":{"host":"sandstack"}}`)
	admin.send(http.MethodDelete, path, "")
	admin.send(http.MethodDelete, consumer, "")
}

// changeNodes takes a node through its states and competes for allocations.
func changeNodes(system *tenant, random *rand.Rand) {
	node := bareMetalPath + "/nodes/" + identifier(system.createNode())
	provision := func(target string) {
		system.send(http.MethodPut, node+"/states/provision", fmt.Sprintf(`{"target":%q}`, target))
	}
	system.control([]string{http.MethodPut, http.MethodDelete}[random.Intn(2)], "/bare-metal/hold-operations")
	provision("manage")
	finishNodes(system, random)
	provision("provide")
	finishNodes(system, random)
	system.send(http.MethodPut, node+"/states/power", `{"target":"power on"}`)
	finishNodes(system, random)
	system.send(http.MethodPost, bareMetalPath+"/allocations", `{"resource_class":"web"}`)
	provision([]string{"active", "manage"}[random.Intn(2)])
	for _, collection := range []string{"allocations", "nodes"} {
		listed := system.list(bareMetalPath+"/"+collection, collection)
		if len(listed) > 0 && random.Intn(2) == 0 {
			picked := identifier(listed[random.Intn(len(listed))])
			system.send(http.MethodDelete, bareMetalPath+"/"+collection+"/"+picked, "")
		}
	}
	provision("deleted")
}

func (c *tenant) createNode() map[string]any {
	_, node := c.send(
		http.MethodPost, bareMetalPath+"/nodes", `{"driver":"fake-hardware","resource_class":"web"}`)
	return node
}

func finishNodes(system *tenant, random *rand.Rand) {
	for _, node := range system.list(bareMetalPath+"/nodes", "nodes") {
		outcome := "complete-operation"
		if random != nil && random.Intn(4) == 0 {
			outcome = []string{"fail-operation", "await-callback", "enter-hold"}[random.Intn(3)]
		}
		system.control(http.MethodPut, "/bare-metal/nodes/"+identifier(node)+"/"+outcome)
	}
}

func (c *tenant) consumers() []string {
	_, answer := c.send(http.MethodGet, hostProvider+"/allocations", "")
	allocations, _ := answer["allocations"].(map[string]any)
	return slices.Sorted(maps.Keys(allocations))
}

func finishOwn(client *tenant) {
	for _, zone := range client.list(dnsPath+"/zones", "zones") {
		client.control(http.MethodPut, "/dns/zones/"+zone["id"].(string)+"/complete-change")
	}
	for _, order := range client.list(keyManagerPath+"/orders", "orders") {
		client.control(http.MethodPut, "/key-manager/orders/"+identifier(order)+"/complete-create")
	}
}

func (w *workload) run(
	clients []*tenant, admin, system *tenant, rounds int, networks [][2]string, reset bool,
) {
	var workers, helpers sync.WaitGroup
	done := make(chan struct{})
	for i, client := range clients {
		for seed := range 2 {
			workers.Go(func() {
				random := rand.New(rand.NewSource(int64(i*10 + seed)))
				for range rounds {
					networkID, subnetID := networks[i][0], networks[i][1]
					if reset {
						networkID, subnetID = client.network(fmt.Sprintf("10.%d.0.0/16", 50+random.Intn(100)))
					}
					client.build(random, networkID, subnetID)
				}
			})
		}
		helpers.Go(func() {
			random := rand.New(rand.NewSource(int64(1000 + i)))
			for running(done) {
				client.disturb(random)
				finishOwn(client)
			}
		})
	}
	helpers.Go(func() {
		random := rand.New(rand.NewSource(1))
		for running(done) {
			hold := workHolds[random.Intn(len(workHolds))]
			w.control([]string{http.MethodPut, http.MethodDelete}[random.Intn(2)], hold)
			finish(admin, random)
		}
	})
	helpers.Go(func() {
		random := rand.New(rand.NewSource(2))
		for running(done) {
			changeHost(admin, random)
			w.control(http.MethodPut, "/dns/remove-stale-ptr-records")
		}
	})
	for seed := range 2 {
		workers.Go(func() {
			random := rand.New(rand.NewSource(int64(500 + seed)))
			for range rounds {
				changeNodes(system, random)
			}
		})
	}
	if reset {
		helpers.Go(func() {
			for running(done) {
				time.Sleep(100 * time.Millisecond)
				w.control(http.MethodPost, "/reset")
			}
		})
	}
	workers.Wait()
	close(done)
	helpers.Wait()
}

func running(done <-chan struct{}) bool {
	select {
	case <-done:
		return false
	default:
		return true
	}
}

// identifier reads the ID, which Bare Metal names uuid and Key Manager shows
// only in a reference.
func identifier(resource map[string]any) string {
	for _, member := range []string{"id", "uuid", "secret_ref", "order_ref"} {
		if value, _ := resource[member].(string); value != "" {
			return value[strings.LastIndex(value, "/")+1:]
		}
	}
	return ""
}

func identifiers(resources []map[string]any) []string {
	found := []string{}
	for _, resource := range resources {
		found = append(found, identifier(resource))
	}
	slices.Sort(found)
	return found
}

func TestEveryServiceStaysConsistentUnderConcurrentWork(t *testing.T) {
	instance := startOptionalServices(t, enableEveryService)
	work := newWorkload(t, instance)
	adminLogin := func() string {
		_, headers, _ := work.call("", http.MethodPost, "/_sandstack/identity/admin-token", "")
		return headers.Get("X-Subject-Token")
	}
	const (
		adminProject   = "d0c1b2a39e8f4c7d8b6a5f4e3d2c1b0a"
		primaryProject = "b61cd510a075482f8b00e527107a6496"
	)
	admin := work.tenant(adminProject, adminLogin)
	primary := work.tenant(primaryProject, func() string {
		_, headers, _ := work.call("", http.MethodPost, tokensPath, scopedPasswordRequest)
		return headers.Get("X-Subject-Token")
	})
	system := work.tenant("", func() string {
		_, headers, _ := work.call("", http.MethodPost, "/_sandstack/identity/admin-token", `{"scope":"system"}`)
		return headers.Get("X-Subject-Token")
	})
	status, _, body := request(t, instance, http.MethodPatch, "/image/v2/images/"+fixtureImageID,
		`[{"op":"replace","path":"/visibility","value":"public"}]`, map[string]string{
			"X-Auth-Token": issueAdminToken(t, instance, "").ID,
			"Content-Type": "application/openstack-images-v2.1-json-patch",
		})
	require.Equal(t, http.StatusOK, status, "%s", body)
	clients := []*tenant{primary}
	for _, name := range []string{"second", "third"} {
		project := admin.create(identityPath+"/projects",
			fmt.Sprintf(`{"project":{"name":%q,"domain_id":"default"}}`, name), "project")
		require.NotEmpty(t, project)
		token := imagePolicyToken(t, instance, project, "member")
		clients = append(clients, work.tenant(project, func() string { return token }))
	}
	networks := make([][2]string, len(clients))
	for i, client := range clients {
		unlimited, _ := admin.send(http.MethodPut, workVolumePath+"/os-quota-sets/"+client.project,
			`{"quota_set":{"volumes":-1,"snapshots":-1,"gigabytes":-1}}`)
		require.Equal(t, http.StatusOK, unlimited)
		unlimited, _ = admin.send(http.MethodPut, computePath+"/os-quota-sets/"+client.project,
			`{"quota_set":{"instances":-1,"cores":-1,"ram":-1}}`)
		require.Equal(t, http.StatusOK, unlimited)
		networks[i][0], networks[i][1] = client.network("10.9.0.0/16")
		require.NotEmpty(t, networks[i][1])
	}

	work.run(clients, admin, system, 8, networks, false)
	for _, hold := range workHolds {
		work.control(http.MethodDelete, hold)
	}
	finish(admin, nil)
	// Cleaning follows a completed deletion.
	finishNodes(system, nil)
	finishNodes(system, nil)
	assertLinksAgree(t, admin)
	assertNodesAgree(t, system)
	deleteEverything(t, clients)
	assert.Empty(t, admin.consumers(), "claims of deleted servers")

	require.Equal(t, http.StatusNoContent, work.control(http.MethodPost, "/reset"))
	pristine := listEverything(admin, primary)

	work.run([]*tenant{primary, admin}, work.tenant(adminProject, adminLogin), system, 8, make([][2]string, 2), true)

	require.Equal(t, http.StatusNoContent, work.control(http.MethodPost, "/reset"))
	assert.Equal(t, pristine, listEverything(admin, primary))
	system.token.Store(system.login())
	assert.Empty(t, system.list(bareMetalPath+"/nodes", "nodes"))
	assert.Empty(t, system.list(bareMetalPath+"/allocations", "allocations"))
	assert.Empty(t, work.failures)
	t.Log(work.answers)
}

func listEverything(clients ...*tenant) map[string][]string {
	everything := map[string][]string{}
	for i, client := range clients {
		client.token.Store(client.login())
		for _, collection := range append(slices.Clone(workCollections),
			struct{ path, name string }{workNetworkPath + "/networks", "networks"},
			struct{ path, name string }{workNetworkPath + "/routers", "routers"},
			struct{ path, name string }{identityPath + "/auth/projects", "projects"}) {
			everything[fmt.Sprint(i, collection.path)] = identifiers(client.list(collection.path, collection.name))
		}
		everything[fmt.Sprint(i, "consumers")] = client.consumers()
	}
	return everything
}

// assertLinksAgree compares what the services say about each other's
// resources.
func assertLinksAgree(t *testing.T, admin *tenant) {
	t.Helper()
	servers := admin.list(computePath+"/servers/detail?all_tenants=1&limit=1000", "servers")
	volumes := admin.list(workVolumePath+"/volumes/detail?all_tenants=1&limit=1000", "volumes")
	ports := admin.list(workNetworkPath+"/ports", "ports")
	balancers := identifiers(admin.list(loadBalancerPath+"/loadbalancers", "loadbalancers"))
	serverIDs, volumeIDs := identifiers(servers), identifiers(volumes)
	for _, port := range ports {
		owner, _ := port["device_owner"].(string)
		device, _ := port["device_id"].(string)
		if strings.HasPrefix(owner, "compute:") {
			assert.Contains(t, serverIDs, device, "port %v", port)
		}
		if owner == "Octavia" {
			assert.Contains(t, balancers, strings.TrimPrefix(device, "lb-"), "port %v", port)
		}
	}
	attached := map[string]string{}
	for _, volume := range volumes {
		attachments, _ := volume["attachments"].([]any)
		for _, attachment := range attachments {
			server := attachment.(map[string]any)["server_id"].(string)
			if volume["status"] == "in-use" {
				attached[volume["id"].(string)] = server
			}
			assert.Contains(t, serverIDs, server, "volume %v", volume)
		}
		assert.Contains(t, []any{"available", "in-use", "reserved"}, volume["status"], "volume %v", volume)
	}
	for _, server := range servers {
		assert.Contains(t, []any{"ACTIVE", "ERROR", "VERIFY_RESIZE", "SHELVED_OFFLOADED"}, server["status"])
		mapped, _ := server["os-extended-volumes:volumes_attached"].([]any)
		for _, item := range mapped {
			id := item.(map[string]any)["id"].(string)
			// Cinder lets a client delete the volumes of an offloaded server.
			if server["status"] == "ACTIVE" || server["status"] == "VERIFY_RESIZE" {
				assert.Contains(t, volumeIDs, id, "server %v", server["id"])
				assert.Equal(t, server["id"], attached[id], "volume %s", id)
			}
			delete(attached, id)
		}
	}
	assert.Empty(t, attached, "volumes attached to servers that do not list them")

	consumers := admin.consumers()
	for _, server := range servers {
		switch server["status"] {
		case "ACTIVE", "VERIFY_RESIZE":
			assert.Contains(t, consumers, server["id"])
		case "SHELVED_OFFLOADED":
			assert.NotContains(t, consumers, server["id"])
		}
	}
}

// assertNodesAgree checks that no node stays locked and that nodes and
// allocations name each other.
func assertNodesAgree(t *testing.T, system *tenant) {
	t.Helper()
	allocated := map[string]string{}
	for _, node := range system.list(bareMetalPath+"/nodes/detail", "nodes") {
		assert.Nil(t, node["reservation"], "node %v", node)
		if allocation, ok := node["allocation_uuid"].(string); ok {
			allocated[allocation] = identifier(node)
		}
	}
	served := map[string]string{}
	for _, allocation := range system.list(bareMetalPath+"/allocations", "allocations") {
		assert.Contains(t, []any{"active", "error"}, allocation["state"], "allocation %v", allocation)
		if node, ok := allocation["node_uuid"].(string); ok {
			served[identifier(allocation)] = node
		}
	}
	assert.Equal(t, served, allocated)
}

func deleteEverything(t *testing.T, clients []*tenant) {
	t.Helper()
	for _, client := range clients {
		for _, balancer := range identifiers(client.list(loadBalancerPath+"/loadbalancers", "loadbalancers")) {
			status, answer := client.send(http.MethodDelete, loadBalancerPath+"/loadbalancers/"+balancer+"?cascade=true", "")
			assert.Equal(t, http.StatusNoContent, status, "%v", answer)
		}
		for _, collection := range workCollections[1:6] {
			for _, id := range identifiers(client.list(collection.path, collection.name)) {
				client.send(http.MethodDelete, strings.TrimSuffix(collection.path, "/detail")+"/"+id, "")
			}
			left := client.list(collection.path, collection.name)
			for _, resource := range left {
				owner, _ := resource["device_owner"].(string)
				assert.True(t, strings.HasPrefix(owner, "network:"), "%s left %v", collection.name, resource)
			}
		}
	}
}
