package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jsonShape renders the sorted keys, the nesting, and the JSON types of a
// value. A list shows each distinct item shape once.
func jsonShape(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		var items []string
		for _, item := range typed {
			items = append(items, jsonShape(item))
		}
		slices.Sort(items)
		return "[" + strings.Join(slices.Compact(items), " | ") + "]"
	}
	fields := value.(map[string]any)
	var members []string
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		members = append(members, key+":"+jsonShape(fields[key]))
	}
	return "{" + strings.Join(members, " ") + "}"
}

// The shapes were compared with Nova's API samples, whose fake services leave
// some values null. A stated type may therefore differ from the sample's null.
//
// https://github.com/openstack/nova/tree/f965b100c43f86fb9a92da68223ce60fce532bcb/doc/api_samples
func TestNovaResponseShapesWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "numa", map[string]string{"hw:numa_nodes": "2"})
	_, projectID := primaryComputeToken(t, fixture.instance)
	admin := computeRoleToken(t, fixture.instance, projectID, "admin")
	call := func(token, version, method, path, content string, want int) any {
		t.Helper()
		status, _, body := computeVersionCall(t, fixture.instance, token, version, method, path, content)
		require.Equal(t, want, status, "%s %s %s: %s", version, method, path, body)
		var decoded any
		if len(body) > 0 {
			require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		}
		return decoded
	}

	keyPair := call(fixture.token, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"web","type":"ssh"}}`, http.StatusCreated)
	created := call(fixture.token, "2.52", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"numa",`+
			`"imageRef":"`+fixtureImageID+`","key_name":"web","tags":["blue"],"metadata":{"role":"web"},"networks":"auto"}}`,
		http.StatusAccepted)
	server := "/servers/" + created.(map[string]any)["server"].(map[string]any)["id"].(string)
	volumeID := createBootableVolume(t, fixture.instance, fixture.clients.volume)
	attached := call(fixture.token, "2.79", http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`","tag":"data"}}`, http.StatusOK)
	console := call(fixture.token, "2.6", http.MethodPost, server+"/remote-consoles",
		`{"remote_console":{"protocol":"vnc","type":"novnc"}}`, http.StatusOK)
	group := call(fixture.token, "2.64", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"web","policy":"affinity"}}`, http.StatusOK)
	call(admin, "2.1", http.MethodPost, server+"/action", `{"migrate":null}`, http.StatusAccepted)

	for name, shape := range map[string]struct {
		response any
		want     string
	}{
		"key pair create": {keyPair,
			`{keypair:{fingerprint:string name:string private_key:string public_key:string type:string ` +
				`user_id:string}}`},
		"server create": {created,
			`{server:{OS-DCF:diskConfig:string adminPass:string id:string links:[{href:string rel:string}] ` +
				`security_groups:[{name:string}]}}`},
		"volume attach": {attached,
			`{volumeAttachment:{delete_on_termination:bool device:string id:string serverId:string tag:string ` +
				`volumeId:string}}`},
		"console create": {console, `{remote_console:{protocol:string type:string url:string}}`},
		"group create": {group,
			`{server_group:{id:string members:[] name:string policy:string project_id:string rules:{} ` +
				`user_id:string}}`},
	} {
		assert.Equal(t, shape.want, jsonShape(shape.response), name)
	}

	quotas := "/os-quota-sets/" + projectID
	for _, test := range []struct {
		token, version, path, want string
	}{
		{admin, "2.1", server,
			`{server:{OS-DCF:diskConfig:string OS-EXT-AZ:availability_zone:string OS-EXT-SRV-ATTR:host:string ` +
				`OS-EXT-SRV-ATTR:hypervisor_hostname:string OS-EXT-SRV-ATTR:instance_name:string ` +
				`OS-EXT-STS:power_state:number OS-EXT-STS:task_state:null OS-EXT-STS:vm_state:string ` +
				`OS-SRV-USG:launched_at:string OS-SRV-USG:terminated_at:null accessIPv4:string accessIPv6:string ` +
				`addresses:{fixture-network:[{OS-EXT-IPS-MAC:mac_addr:string OS-EXT-IPS:type:string addr:string ` +
				`version:number}]} config_drive:string created:string flavor:{id:string links:[{href:string ` +
				`rel:string}]} hostId:string id:string image:{id:string links:[{href:string rel:string}]} ` +
				`key_name:string links:[{href:string rel:string}] metadata:{role:string} name:string ` +
				`os-extended-volumes:volumes_attached:[{id:string}] progress:number security_groups:[{name:string}] ` +
				`status:string tenant_id:string updated:string user_id:string}}`},
		{fixture.token, "2.1", server,
			`{server:{OS-DCF:diskConfig:string OS-EXT-AZ:availability_zone:string OS-EXT-STS:power_state:number ` +
				`OS-EXT-STS:task_state:null OS-EXT-STS:vm_state:string OS-SRV-USG:launched_at:string ` +
				`OS-SRV-USG:terminated_at:null accessIPv4:string accessIPv6:string ` +
				`addresses:{fixture-network:[{OS-EXT-IPS-MAC:mac_addr:string OS-EXT-IPS:type:string addr:string ` +
				`version:number}]} config_drive:string created:string flavor:{id:string links:[{href:string ` +
				`rel:string}]} hostId:string id:string image:{id:string links:[{href:string rel:string}]} ` +
				`key_name:string links:[{href:string rel:string}] metadata:{role:string} name:string ` +
				`os-extended-volumes:volumes_attached:[{id:string}] progress:number security_groups:[{name:string}] ` +
				`status:string tenant_id:string updated:string user_id:string}}`},
		{fixture.token, "2.47", server,
			`{server:{OS-DCF:diskConfig:string OS-EXT-AZ:availability_zone:string OS-EXT-STS:power_state:number ` +
				`OS-EXT-STS:task_state:null OS-EXT-STS:vm_state:string OS-SRV-USG:launched_at:string ` +
				`OS-SRV-USG:terminated_at:null accessIPv4:string accessIPv6:string ` +
				`addresses:{fixture-network:[{OS-EXT-IPS-MAC:mac_addr:string OS-EXT-IPS:type:string addr:string ` +
				`version:number}]} config_drive:string created:string description:null flavor:{disk:number ` +
				`ephemeral:number extra_specs:{hw:numa_nodes:string} original_name:string ram:number swap:number ` +
				`vcpus:number} hostId:string id:string image:{id:string links:[{href:string rel:string}]} ` +
				`key_name:string links:[{href:string rel:string}] locked:bool metadata:{role:string} name:string ` +
				`os-extended-volumes:volumes_attached:[{delete_on_termination:bool id:string}] progress:number ` +
				`security_groups:[{name:string}] status:string tags:[string] tenant_id:string updated:string ` +
				`user_id:string}}`},
		{fixture.token, "2.100", server,
			`{server:{OS-DCF:diskConfig:string OS-EXT-AZ:availability_zone:string ` +
				`OS-EXT-SRV-ATTR:hostname:string OS-EXT-STS:power_state:number OS-EXT-STS:task_state:null ` +
				`OS-EXT-STS:vm_state:string OS-SRV-USG:launched_at:string OS-SRV-USG:terminated_at:null ` +
				`accessIPv4:string accessIPv6:string addresses:{fixture-network:[{OS-EXT-IPS-MAC:mac_addr:string ` +
				`OS-EXT-IPS:type:string addr:string version:number}]} config_drive:string created:string ` +
				`description:null flavor:{disk:number ephemeral:number extra_specs:{hw:numa_nodes:string} ` +
				`original_name:string ram:number swap:number vcpus:number} hostId:string id:string image:{id:string ` +
				`links:[{href:string rel:string}] properties:{}} key_name:string links:[{href:string rel:string}] ` +
				`locked:bool locked_reason:null metadata:{role:string} name:string ` +
				`os-extended-volumes:volumes_attached:[{delete_on_termination:bool id:string}] ` +
				`pinned_availability_zone:null progress:number scheduler_hints:{} security_groups:[{name:string}] ` +
				`server_groups:[] status:string tags:[string] tenant_id:string trusted_image_certificates:null ` +
				`updated:string user_id:string}}`},
		{fixture.token, "2.1", "/servers?limit=1",
			`{servers:[{id:string links:[{href:string rel:string}] name:string}] servers_links:[{href:string ` +
				`rel:string}]}`},
		{fixture.token, "2.70", server + "/os-interface",
			`{interfaceAttachments:[{fixed_ips:[{ip_address:string subnet_id:string}] mac_addr:string ` +
				`net_id:string port_id:string port_state:string tag:null}]}`},
		{fixture.token, "2.49", server + "/os-volume_attachments",
			`{volumeAttachments:[{device:string id:string serverId:string volumeId:string}]}`},
		{fixture.token, "2.89", server + "/os-volume_attachments",
			`{volumeAttachments:[{attachment_id:string bdm_uuid:string delete_on_termination:bool device:string ` +
				`serverId:string tag:string volumeId:string}]}`},
		{fixture.token, "2.78", server + "/topology",
			`{nodes:[{memory_mb:number siblings:[] vcpu_set:[number]}] pagesize_kb:null}`},
		{admin, "2.78", server + "/topology",
			`{nodes:[{cpu_pinning:{} host_node:number memory_mb:number siblings:[] vcpu_set:[number]}] ` +
				`pagesize_kb:null}`},
		{admin, "2.48", server + "/diagnostics",
			`{config_drive:bool cpu_details:[{id:number time:number utilisation:number}] ` +
				`disk_details:[{errors_count:number read_bytes:number read_requests:number write_bytes:number ` +
				`write_requests:number}] driver:string hypervisor:string hypervisor_os:string ` +
				`memory_details:{maximum:number used:number} nic_details:[{mac_address:string rx_drop:number ` +
				`rx_errors:number rx_octets:number rx_packets:number rx_rate:number tx_drop:number tx_errors:number ` +
				`tx_octets:number tx_packets:number tx_rate:number}] num_cpus:number num_disks:number ` +
				`num_nics:number state:string uptime:number}`},
		{fixture.token, "2.10", "/os-keypairs/web",
			`{keypair:{created_at:string deleted:bool deleted_at:null fingerprint:string id:number name:string ` +
				`public_key:string type:string updated_at:null user_id:string}}`},
		{fixture.token, "2.35", "/os-keypairs?limit=1",
			`{keypairs:[{keypair:{fingerprint:string name:string public_key:string type:string}}] ` +
				`keypairs_links:[{href:string rel:string}]}`},
		{fixture.token, "2.1", "/flavors/numa",
			`{flavor:{OS-FLV-DISABLED:disabled:bool OS-FLV-EXT-DATA:ephemeral:number disk:number id:string ` +
				`links:[{href:string rel:string}] name:string os-flavor-access:is_public:bool ram:number ` +
				`rxtx_factor:number swap:string vcpus:number}}`},
		{fixture.token, "2.61", "/flavors/numa",
			`{flavor:{OS-FLV-DISABLED:disabled:bool OS-FLV-EXT-DATA:ephemeral:number description:null ` +
				`disk:number extra_specs:{hw:numa_nodes:string} id:string links:[{href:string rel:string}] ` +
				`name:string os-flavor-access:is_public:bool ram:number rxtx_factor:number swap:string ` +
				`vcpus:number}}`},
		{fixture.token, "2.102", "/flavors/numa",
			`{flavor:{OS-FLV-EXT-DATA:ephemeral:number description:null disk:number ` +
				`extra_specs:{hw:numa_nodes:string} id:string links:[{href:string rel:string}] name:string ` +
				`os-flavor-access:is_public:bool ram:number swap:number vcpus:number}}`},
		{fixture.token, "2.1", "/limits",
			`{limits:{absolute:{maxImageMeta:number maxPersonality:number maxPersonalitySize:number ` +
				`maxSecurityGroupRules:number maxSecurityGroups:number maxServerGroupMembers:number ` +
				`maxServerGroups:number maxServerMeta:number maxTotalCores:number maxTotalFloatingIps:number ` +
				`maxTotalInstances:number maxTotalKeypairs:number maxTotalRAMSize:number totalCoresUsed:number ` +
				`totalFloatingIpsUsed:number totalInstancesUsed:number totalRAMUsed:number ` +
				`totalSecurityGroupsUsed:number totalServerGroupsUsed:number} rate:[]}}`},
		{fixture.token, "2.57", "/limits",
			`{limits:{absolute:{maxServerGroupMembers:number maxServerGroups:number maxServerMeta:number ` +
				`maxTotalCores:number maxTotalInstances:number maxTotalKeypairs:number maxTotalRAMSize:number ` +
				`totalCoresUsed:number totalInstancesUsed:number totalRAMUsed:number totalServerGroupsUsed:number} ` +
				`rate:[]}}`},
		{fixture.token, "2.57", quotas,
			`{quota_set:{cores:number id:string instances:number key_pairs:number metadata_items:number ` +
				`ram:number server_group_members:number server_groups:number}}`},
		{admin, "2.57", quotas + "/detail",
			`{quota_set:{cores:{in_use:number limit:number reserved:number} id:string instances:{in_use:number ` +
				`limit:number reserved:number} key_pairs:{in_use:number limit:number reserved:number} ` +
				`metadata_items:{in_use:number limit:number reserved:number} ram:{in_use:number limit:number ` +
				`reserved:number} server_group_members:{in_use:number limit:number reserved:number} ` +
				`server_groups:{in_use:number limit:number reserved:number}}}`},
		{admin, "2.53", "/os-services?binary=nova-compute",
			`{services:[{binary:string disabled_reason:null forced_down:bool host:string id:string state:string ` +
				`status:string updated_at:string zone:string}]}`},
		{admin, "2.28", "/os-hypervisors/1",
			`{hypervisor:{cpu_info:{arch:string features:[string] model:string topology:{cores:number ` +
				`sockets:number threads:number} vendor:string} current_workload:number disk_available_least:number ` +
				`free_disk_gb:number free_ram_mb:number host_ip:string hypervisor_hostname:string ` +
				`hypervisor_type:string hypervisor_version:number id:number local_gb:number local_gb_used:number ` +
				`memory_mb:number memory_mb_used:number running_vms:number service:{disabled_reason:null host:string ` +
				`id:number} state:string status:string vcpus:number vcpus_used:number}}`},
		{admin, "2.88", "/os-hypervisors/detail",
			`{hypervisors:[{host_ip:string hypervisor_hostname:string hypervisor_type:string ` +
				`hypervisor_version:number id:string service:{disabled_reason:null host:string id:string} ` +
				`state:string status:string uptime:null}]}`},
		{admin, "2.1", "/os-migrations",
			`{migrations:[{created_at:string dest_compute:null dest_host:null dest_node:null id:number ` +
				`instance_uuid:string new_instance_type_id:number old_instance_type_id:number source_compute:string ` +
				`source_node:string status:string updated_at:string}]}`},
		{admin, "2.80", "/os-migrations",
			`{migrations:[{created_at:string dest_compute:null dest_host:null dest_node:null id:number ` +
				`instance_uuid:string migration_type:string new_instance_type_id:number old_instance_type_id:number ` +
				`project_id:string source_compute:string source_node:string status:string updated_at:string ` +
				`user_id:string uuid:string}]}`},
		{admin, "2.40", "/os-simple-tenant-usage/" + projectID,
			`{tenant_usage:{server_usages:[{ended_at:null flavor:string hours:number instance_id:string ` +
				`local_gb:number memory_mb:number name:string started_at:string state:string tenant_id:string ` +
				`uptime:number vcpus:number}] start:string stop:string tenant_id:string total_hours:number ` +
				`total_local_gb_usage:number total_memory_mb_usage:number total_vcpus_usage:number}}`},
	} {
		role := "member"
		if test.token == admin {
			role = "admin"
		}
		resource := strings.NewReplacer(server, "server", projectID, "project", "/", " ").Replace(test.path)
		t.Run(fmt.Sprintf("%s %s %s", role, test.version, resource), func(t *testing.T) {
			response := call(test.token, test.version, http.MethodGet, test.path, "", http.StatusOK)

			assert.Equal(t, test.want, jsonShape(response))
		})
	}
}
