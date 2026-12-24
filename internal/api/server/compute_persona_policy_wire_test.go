package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type personaLevel int

const (
	levelAny personaLevel = iota
	levelReader
	levelMember
	levelManager
	levelAdmin
)

type personaOperation struct {
	rule    string
	level   personaLevel
	method  string
	path    string
	body    string
	version string
}

func personaOperations(projectID, groupID, floating string) []personaOperation {
	return []personaOperation{
		{"os-admin-actions:reset_state", levelAdmin, "POST", "/servers/" + fixtureServerID + "/action", `{"os-resetState":{"state":"active"}}`, ""},
		{"os-admin-actions:inject_network_info", levelAdmin, "POST", "/servers/" + fixtureServerID + "/action", `{"injectNetworkInfo":null}`, ""},
		{"os-admin-password", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"changePassword":{"adminPass":"fixture"}}`, ""},
		{"os-console-output", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-getConsoleOutput":{}}`, ""},
		{"os-create-backup", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"createBackup":{"name":"b","backup_type":"daily","rotation":1}}`, ""},
		{"os-deferred-delete:restore", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"restore":null}`, ""},
		{"os-deferred-delete:force", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"forceDelete":null}`, ""},
		{"os-evacuate", levelAdmin, "POST", "/servers/" + fixtureServerID + "/action", `{"evacuate":{"onSharedStorage":false}}`, ""},
		{"os-floating-ips:add", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"addFloatingIp":{"address":"192.0.2.10"}}`, ""},
		{"os-floating-ips:remove", levelAdmin, "POST", "/servers/" + fixtureServerID + "/action", `{"removeFloatingIp":{"address":"` + floating + `"}}`, ""},
		{"os-lock-server:lock", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"lock":null}`, ""},
		{"os-lock-server:unlock", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"unlock":null}`, ""},
		{"os-migrate-server:migrate", levelManager, "POST", "/servers/" + fixtureServerID + "/action", `{"migrate":null}`, ""},
		{"os-migrate-server:migrate_live", levelManager, "POST", "/servers/" + fixtureServerID + "/action", `{"os-migrateLive":{"host":null,"block_migration":"auto"}}`, "2.30"},
		{"os-multinic:add", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"addFixedIp":{"networkId":"network"}}`, ""},
		{"os-multinic:remove", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"removeFixedIp":{"address":"10.0.0.9"}}`, ""},
		{"os-pause-server:pause", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"pause":null}`, ""},
		{"os-pause-server:unpause", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"unpause":null}`, ""},
		{"os-remote-consoles", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-getSerialConsole":{"type":"serial"}}`, ""},
		{"os-remote-consoles", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-getSPICEConsole":{"type":"spice-html5"}}`, ""},
		{"os-remote-consoles", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-getVNCConsole":{"type":"novnc"}}`, ""},
		{"os-rescue", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"rescue":null}`, ""},
		{"os-unrescue", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"unrescue":null}`, ""},
		{"os-security-groups:add", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"addSecurityGroup":{"name":"default"}}`, ""},
		{"os-security-groups:remove", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"removeSecurityGroup":{"name":"default"}}`, ""},
		{"servers:confirm_resize", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"confirmResize":null}`, ""},
		{"servers:revert_resize", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"revertResize":null}`, ""},
		{"servers:reboot", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"reboot":{"type":"SOFT"}}`, ""},
		{"servers:resize", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"resize":{"flavorRef":"2"}}`, ""},
		{"servers:rebuild", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`, ""},
		{"servers:create_image", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"createImage":{"name":"i"}}`, ""},
		{"servers:start", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-start":null}`, ""},
		{"servers:stop", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"os-stop":null}`, ""},
		{"servers:trigger_crash_dump", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"trigger_crash_dump":null}`, "2.17"},
		{"os-shelve:shelve", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"shelve":null}`, ""},
		{"os-shelve:unshelve", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"unshelve":null}`, ""},
		{"os-shelve:shelve_offload", levelAdmin, "POST", "/servers/" + fixtureServerID + "/action", `{"shelveOffload":null}`, ""},
		{"os-suspend-server:resume", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"resume":null}`, ""},
		{"os-suspend-server:suspend", levelMember, "POST", "/servers/" + fixtureServerID + "/action", `{"suspend":null}`, ""},
		{"os-aggregates:set_metadata", levelAdmin, "POST", "/os-aggregates/1/action", `{"set_metadata":{"metadata":{}}}`, ""},
		{"os-aggregates:add_host", levelAdmin, "POST", "/os-aggregates/1/action", `{"add_host":{"host":"h"}}`, ""},
		{"os-aggregates:remove_host", levelAdmin, "POST", "/os-aggregates/1/action", `{"remove_host":{"host":"h"}}`, ""},
		{"os-aggregates:create", levelAdmin, "POST", "/os-aggregates", `{"aggregate":{"name":"n"}}`, ""},
		{"os-aggregates:index", levelAdmin, "GET", "/os-aggregates", "", ""},
		{"os-aggregates:show", levelAdmin, "GET", "/os-aggregates/1", "", ""},
		{"os-aggregates:update", levelAdmin, "PUT", "/os-aggregates/1", `{"aggregate":{"name":"n"}}`, ""},
		{"os-aggregates:delete", levelAdmin, "DELETE", "/os-aggregates/1", "", ""},
		{"compute:aggregates:images", levelAdmin, "POST", "/os-aggregates/1/images", `{"cache":[{"id":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}]}`, "2.81"},
		{"os-assisted-volume-snapshots:create", levelAdmin, "POST", "/os-assisted-volume-snapshots", `{"snapshot":{"volume_id":"v","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`, ""},
		{"os-assisted-volume-snapshots:delete", levelAdmin, "DELETE", "/os-assisted-volume-snapshots/s?delete_info=%7B%22volume_id%22%3A%22v%22%7D", "", ""},
		{"os-attach-interfaces:list", levelReader, "GET", "/servers/" + fixtureServerID + "/os-interface", "", ""},
		{"os-attach-interfaces:show", levelReader, "GET", "/servers/" + fixtureServerID + "/os-interface/p", "", ""},
		{"os-attach-interfaces:create", levelMember, "POST", "/servers/" + fixtureServerID + "/os-interface", `{"interfaceAttachment":{}}`, ""},
		{"os-attach-interfaces:delete", levelMember, "DELETE", "/servers/" + fixtureServerID + "/os-interface/p", "", ""},
		{"os-availability-zone:list", levelAny, "GET", "/os-availability-zone", "", ""},
		{"os-availability-zone:detail", levelAdmin, "GET", "/os-availability-zone/detail", "", ""},
		{"os-baremetal-nodes:list", levelAdmin, "GET", "/os-baremetal-nodes", "", ""},
		{"os-baremetal-nodes:show", levelAdmin, "GET", "/os-baremetal-nodes/n", "", ""},
		{"os-console-auth-tokens", levelAdmin, "GET", "/os-console-auth-tokens/t", "", "2.31"},
		{"os-flavor-access:add_tenant_access", levelAdmin, "POST", "/flavors/1/action", `{"addTenantAccess":{"tenant":"p"}}`, ""},
		{"os-flavor-access:remove_tenant_access", levelAdmin, "POST", "/flavors/1/action", `{"removeTenantAccess":{"tenant":"p"}}`, ""},
		{"os-flavor-access", levelAdmin, "GET", "/flavors/1/os-flavor-access", "", ""},
		{"os-flavor-extra-specs:index", levelReader, "GET", "/flavors/1/os-extra_specs", "", ""},
		{"os-flavor-extra-specs:show", levelReader, "GET", "/flavors/1/os-extra_specs/k", "", ""},
		{"os-flavor-extra-specs:create", levelAdmin, "POST", "/flavors/1/os-extra_specs", `{"extra_specs":{"k":"v"}}`, ""},
		{"os-flavor-extra-specs:update", levelAdmin, "PUT", "/flavors/1/os-extra_specs/k", `{"k":"v"}`, ""},
		{"os-flavor-extra-specs:delete", levelAdmin, "DELETE", "/flavors/1/os-extra_specs/k", "", ""},
		{"os-flavor-manage:create", levelAdmin, "POST", "/flavors", `{"flavor":{"name":"n","ram":64,"vcpus":1,"disk":1}}`, ""},
		{"os-flavor-manage:update", levelAdmin, "PUT", "/flavors/1", `{"flavor":{"description":"d"}}`, "2.55"},
		{"os-flavor-manage:delete", levelAdmin, "DELETE", "/flavors/1", "", ""},
		{"os-floating-ip-pools", levelAny, "GET", "/os-floating-ip-pools", "", ""},
		{"os-floating-ips:list", levelReader, "GET", "/os-floating-ips", "", ""},
		{"os-floating-ips:create", levelMember, "POST", "/os-floating-ips", `{}`, ""},
		{"os-floating-ips:show", levelReader, "GET", "/os-floating-ips/f", "", ""},
		{"os-floating-ips:delete", levelMember, "DELETE", "/os-floating-ips/f", "", ""},
		{"os-hosts:list", levelAdmin, "GET", "/os-hosts", "", ""},
		{"os-hosts:show", levelAdmin, "GET", "/os-hosts/h", "", ""},
		{"os-hosts:update", levelAdmin, "PUT", "/os-hosts/h", `{"status":"enable"}`, ""},
		{"os-hosts:reboot", levelAdmin, "GET", "/os-hosts/h/reboot", "", ""},
		{"os-hosts:shutdown", levelAdmin, "GET", "/os-hosts/h/shutdown", "", ""},
		{"os-hosts:start", levelAdmin, "GET", "/os-hosts/h/startup", "", ""},
		{"os-hypervisors:list", levelAdmin, "GET", "/os-hypervisors", "", ""},
		{"os-hypervisors:list-detail", levelAdmin, "GET", "/os-hypervisors/detail", "", ""},
		{"os-hypervisors:statistics", levelAdmin, "GET", "/os-hypervisors/statistics", "", ""},
		{"os-hypervisors:show", levelAdmin, "GET", "/os-hypervisors/1", "", ""},
		{"os-hypervisors:uptime", levelAdmin, "GET", "/os-hypervisors/1/uptime", "", ""},
		{"os-hypervisors:search", levelAdmin, "GET", "/os-hypervisors/h/search", "", ""},
		{"os-hypervisors:servers", levelAdmin, "GET", "/os-hypervisors/h/servers", "", ""},
		{"os-instance-actions:list", levelReader, "GET", "/servers/" + fixtureServerID + "/os-instance-actions", "", ""},
		{"os-instance-usage-audit-log:list", levelAdmin, "GET", "/os-instance_usage_audit_log", "", ""},
		{"os-instance-usage-audit-log:show", levelAdmin, "GET", "/os-instance_usage_audit_log/2026-01-01%2000:00:00", "", ""},
		{"ips:index", levelReader, "GET", "/servers/" + fixtureServerID + "/ips", "", ""},
		{"ips:show", levelReader, "GET", "/servers/" + fixtureServerID + "/ips/private", "", ""},
		{"os-keypairs:index", levelAdmin, "GET", "/os-keypairs?user_id=someone", "", "2.10"},
		{"os-keypairs:create", levelAdmin, "POST", "/os-keypairs", `{"keypair":{"name":"k","user_id":"someone"}}`, "2.10"},
		{"os-keypairs:show", levelAdmin, "GET", "/os-keypairs/k?user_id=someone", "", "2.10"},
		{"os-keypairs:delete", levelAdmin, "DELETE", "/os-keypairs/k?user_id=someone", "", "2.10"},
		{"limits", levelAny, "GET", "/limits", "", ""},
		{"os-migrations:index", levelManager, "GET", "/os-migrations?project_id=" + projectID, "", "2.80"},
		{"os-networks:list", levelReader, "GET", "/os-networks", "", ""},
		{"os-networks:show", levelReader, "GET", "/os-networks/n", "", ""},
		{"os-quota-class-sets:show", levelAdmin, "GET", "/os-quota-class-sets/default", "", ""},
		{"os-quota-class-sets:update", levelAdmin, "PUT", "/os-quota-class-sets/default", `{"quota_class_set":{"cores":1}}`, ""},
		{"os-quota-sets:update", levelAdmin, "PUT", "/os-quota-sets/" + projectID, `{"quota_set":{"cores":1}}`, ""},
		{"os-quota-sets:delete", levelAdmin, "DELETE", "/os-quota-sets/" + projectID, "", ""},
		{"os-quota-sets:show", levelReader, "GET", "/os-quota-sets/" + projectID, "", ""},
		{"os-quota-sets:detail", levelReader, "GET", "/os-quota-sets/" + projectID + "/detail", "", ""},
		{"os-quota-sets:defaults", levelAny, "GET", "/os-quota-sets/" + projectID + "/defaults", "", ""},
		{"os-remote-consoles", levelMember, "POST", "/servers/" + fixtureServerID + "/remote-consoles", `{"remote_console":{"protocol":"vnc","type":"novnc"}}`, "2.6"},
		{"os-security-groups:get", levelReader, "GET", "/os-security-groups", "", ""},
		{"os-security-groups:show", levelReader, "GET", "/os-security-groups/g", "", ""},
		{"os-security-groups:create", levelMember, "POST", "/os-security-groups", `{"security_group":{"name":"n","description":"d"}}`, ""},
		{"os-security-groups:update", levelMember, "PUT", "/os-security-groups/g", `{"security_group":{"name":"n","description":"d"}}`, ""},
		{"os-security-groups:delete", levelMember, "DELETE", "/os-security-groups/g", "", ""},
		{"os-security-groups:rule:create", levelMember, "POST", "/os-security-group-rules", `{"security_group_rule":{"parent_group_id":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11","ip_protocol":"tcp","from_port":1,"to_port":1}}`, ""},
		{"os-security-groups:rule:delete", levelMember, "DELETE", "/os-security-group-rules/r", "", ""},
		{"os-security-groups:list", levelReader, "GET", "/servers/" + fixtureServerID + "/os-security-groups", "", ""},
		{"os-server-diagnostics", levelAdmin, "GET", "/servers/" + fixtureServerID + "/diagnostics", "", ""},
		{"os-server-external-events:create", levelAdmin, "POST", "/os-server-external-events", `{"events":[{"name":"network-changed","server_uuid":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}]}`, ""},
		{"os-server-groups:create", levelMember, "POST", "/os-server-groups", `{"server_group":{"name":"g","policies":["affinity"]}}`, ""},
		{"os-server-groups:index", levelReader, "GET", "/os-server-groups", "", ""},
		{"os-server-groups:show", levelReader, "GET", "/os-server-groups/" + groupID, "", ""},
		{"os-server-groups:delete", levelMember, "DELETE", "/os-server-groups/" + groupID, "", ""},
		{"server-metadata:index", levelReader, "GET", "/servers/" + fixtureServerID + "/metadata", "", ""},
		{"server-metadata:show", levelReader, "GET", "/servers/" + fixtureServerID + "/metadata/k", "", ""},
		{"server-metadata:create", levelMember, "POST", "/servers/" + fixtureServerID + "/metadata", `{"metadata":{}}`, ""},
		{"server-metadata:update_all", levelMember, "PUT", "/servers/" + fixtureServerID + "/metadata", `{"metadata":{}}`, ""},
		{"server-metadata:update", levelMember, "PUT", "/servers/" + fixtureServerID + "/metadata/k", `{"meta":{"k":"v"}}`, ""},
		{"server-metadata:delete", levelMember, "DELETE", "/servers/" + fixtureServerID + "/metadata/k", "", ""},
		{"os-server-password:show", levelReader, "GET", "/servers/" + fixtureServerID + "/os-server-password", "", ""},
		{"os-server-password:clear", levelMember, "DELETE", "/servers/" + fixtureServerID + "/os-server-password", "", ""},
		{"os-server-shares:index", levelReader, "GET", "/servers/" + fixtureServerID + "/shares", "", "2.97"},
		{"os-server-shares:create", levelMember, "POST", "/servers/" + fixtureServerID + "/shares", `{"share":{"share_id":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}}`, "2.97"},
		{"os-server-shares:show", levelReader, "GET", "/servers/" + fixtureServerID + "/shares/s", "", "2.97"},
		{"os-server-shares:delete", levelMember, "DELETE", "/servers/" + fixtureServerID + "/shares/s", "", "2.97"},
		{"os-server-tags:delete_all", levelMember, "DELETE", "/servers/" + fixtureServerID + "/tags", "", "2.26"},
		{"os-server-tags:index", levelReader, "GET", "/servers/" + fixtureServerID + "/tags", "", "2.26"},
		{"os-server-tags:update_all", levelMember, "PUT", "/servers/" + fixtureServerID + "/tags", `{"tags":[]}`, "2.26"},
		{"os-server-tags:delete", levelMember, "DELETE", "/servers/" + fixtureServerID + "/tags/t", "", "2.26"},
		{"os-server-tags:update", levelMember, "PUT", "/servers/" + fixtureServerID + "/tags/t", "", "2.26"},
		{"os-server-tags:show", levelReader, "GET", "/servers/" + fixtureServerID + "/tags/t", "", "2.26"},
		{"compute:server:topology:index", levelReader, "GET", "/servers/" + fixtureServerID + "/topology", "", "2.78"},
		{"servers:index", levelReader, "GET", "/servers", "", ""},
		{"servers:detail", levelReader, "GET", "/servers/detail", "", ""},
		{"servers:show", levelReader, "GET", "/servers/" + fixtureServerID, "", ""},
		{"servers:create", levelMember, "POST", "/servers", `{"server":{"name":"n","imageRef":"` + fixtureImageID + `","flavorRef":"1"}}`, ""},
		{"servers:update", levelMember, "PUT", "/servers/" + fixtureServerID, `{"server":{"name":"n"}}`, ""},
		{"servers:delete", levelMember, "DELETE", "/servers/" + fixtureServerID, "", ""},
		{"servers:migrations:index", levelManager, "GET", "/servers/" + fixtureServerID + "/migrations", "", "2.23"},
		{"servers:migrations:show", levelAdmin, "GET", "/servers/" + fixtureServerID + "/migrations/1", "", "2.23"},
		{"servers:migrations:force_complete", levelManager, "POST", "/servers/" + fixtureServerID + "/migrations/1/action", `{"force_complete":null}`, "2.22"},
		{"servers:migrations:delete", levelManager, "DELETE", "/servers/" + fixtureServerID + "/migrations/1", "", "2.24"},
		{"os-services:list", levelAdmin, "GET", "/os-services", "", ""},
		{"os-services:update", levelAdmin, "PUT", "/os-services/6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11", `{"status":"enabled"}`, "2.53"},
		{"os-services:delete", levelAdmin, "DELETE", "/os-services/6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11", "", "2.53"},
		{"os-simple-tenant-usage:show", levelReader, "GET", "/os-simple-tenant-usage/" + projectID, "", ""},
		{"os-simple-tenant-usage:list", levelAdmin, "GET", "/os-simple-tenant-usage", "", ""},
		{"os-tenant-networks:list", levelReader, "GET", "/os-tenant-networks", "", ""},
		{"os-tenant-networks:show", levelReader, "GET", "/os-tenant-networks/n", "", ""},
		{"os-volumes:list", levelReader, "GET", "/os-volumes", "", ""},
		{"os-volumes:detail", levelReader, "GET", "/os-volumes/detail", "", ""},
		{"os-volumes:create", levelMember, "POST", "/os-volumes", `{"volume":{"size":1}}`, ""},
		{"os-volumes:show", levelReader, "GET", "/os-volumes/v", "", ""},
		{"os-volumes:delete", levelMember, "DELETE", "/os-volumes/v", "", ""},
		{"os-volumes:snapshots:list", levelReader, "GET", "/os-snapshots", "", ""},
		{"os-volumes:snapshots:detail", levelReader, "GET", "/os-snapshots/detail", "", ""},
		{"os-volumes:snapshots:create", levelMember, "POST", "/os-snapshots", `{"snapshot":{"volume_id":"v"}}`, ""},
		{"os-volumes:snapshots:show", levelReader, "GET", "/os-snapshots/s", "", ""},
		{"os-volumes:snapshots:delete", levelMember, "DELETE", "/os-snapshots/s", "", ""},
		{"os-volumes-attachments:index", levelReader, "GET", "/servers/" + fixtureServerID + "/os-volume_attachments", "", ""},
		{"os-volumes-attachments:create", levelMember, "POST", "/servers/" + fixtureServerID + "/os-volume_attachments", `{"volumeAttachment":{"volumeId":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}}`, ""},
		{"os-volumes-attachments:show", levelReader, "GET", "/servers/" + fixtureServerID + "/os-volume_attachments/v", "", ""},
		{"os-volumes-attachments:update", levelMember, "PUT", "/servers/" + fixtureServerID + "/os-volume_attachments/6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11", `{"volumeAttachment":{"volumeId":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}}`, "2.85"},
		{"os-volumes-attachments:swap", levelAdmin, "PUT", "/servers/" + fixtureServerID + "/os-volume_attachments/v", `{"volumeAttachment":{"volumeId":"6f07cf8d-3bd2-4b9b-9a6b-6f0b7f2f9c11"}}`, ""},
		{"os-volumes-attachments:delete", levelMember, "DELETE", "/servers/" + fixtureServerID + "/os-volume_attachments/v", "", ""},
	}
}

type personaSandbox struct {
	instance   *httptest.Server
	tokens     []string
	projectID  string
	operations []personaOperation
}

func newPersonaSandbox(t *testing.T) personaSandbox {
	t.Helper()
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/roles", `{"role":{"name":"nobody"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var tokens []string
	for _, role := range []string{"nobody", "reader", "member", "manager", "admin"} {
		tokens = append(tokens, computeRoleToken(t, instance, projectID, role))
	}
	status, _, body := computeCall(t, instance, tokens[levelMember], http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"own","policies":["affinity"]}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var group struct {
		ServerGroup struct {
			ID string `json:"id"`
		} `json:"server_group"`
	}
	require.NoError(t, json.Unmarshal(body, &group))
	status, _, body = computeCall(t, instance, tokens[levelAdmin], http.MethodPost, "/os-aggregates",
		`{"aggregate":{"name":"first"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = computeCall(t, instance, tokens[levelMember], http.MethodPost, "/os-floating-ips", `{}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var address struct {
		FloatingIP struct {
			IP string `json:"ip"`
		} `json:"floating_ip"`
	}
	require.NoError(t, json.Unmarshal(body, &address))
	return personaSandbox{
		instance: instance, tokens: tokens, projectID: projectID,
		operations: personaOperations(projectID, group.ServerGroup.ID, address.FloatingIP.IP),
	}
}

func (s personaSandbox) call(t *testing.T, level personaLevel, operation personaOperation) (int, string) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": s.tokens[level]}
	if operation.version != "" {
		headers["OpenStack-API-Version"] = "compute " + operation.version
	}
	status, _, body := request(t, s.instance, operation.method, computePath+operation.path, operation.body, headers)
	return status, string(body)
}

// https://github.com/openstack/nova/tree/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies
func TestComputeDefaultPolicyByPersonaWire(t *testing.T) {
	sandbox := newPersonaSandbox(t)
	for _, operation := range sandbox.operations {
		refusal := "Policy doesn't allow " + policyName(operation.rule) + " to be performed."
		label := operation.method + " " + operation.path + " " + operation.body
		for level := levelAny; level < operation.level; level++ {
			status, body := sandbox.call(t, level, operation)

			assert.Equal(t, http.StatusForbidden, status, "%d %s: %s", level, label, body)
			assert.Contains(t, body, refusal, "%d %s", level, label)
		}
	}
	for _, operation := range sandbox.operations {
		_, body := sandbox.call(t, operation.level, operation)

		assert.NotContains(t, body, "Policy doesn't allow", "%s %s", operation.method, operation.path)
	}
}

func policyName(rule string) string {
	if strings.HasPrefix(rule, "compute:") {
		return rule
	}
	return "os_compute_api:" + rule
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L76-L93
func TestComputeFieldsFollowPolicyByPersonaWire(t *testing.T) {
	sandbox := newPersonaSandbox(t)
	server := "/servers/" + fixtureServerID
	status, _, body := computeCall(t, sandbox.instance, sandbox.tokens[levelAdmin], http.MethodPost,
		server+"/action", `{"migrate":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	for level := levelReader; level <= levelAdmin; level++ {
		admin := level == levelAdmin
		for _, path := range []string{server, "/servers/detail"} {
			status, shown := sandbox.call(t, level, personaOperation{method: http.MethodGet, path: path, version: "2.90"})

			require.Equal(t, http.StatusOK, status, "%s", shown)
			for _, field := range []string{`"OS-EXT-SRV-ATTR:host"`, `"OS-EXT-SRV-ATTR:user_data"`, `"host_status"`} {
				assert.Equal(t, admin, strings.Contains(shown, field), "%d %s %s", level, path, field)
			}
			assert.Contains(t, shown, `"OS-EXT-SRV-ATTR:hostname"`)
		}
	}
	for _, level := range []personaLevel{levelManager, levelAdmin} {
		status, listed := sandbox.call(t, level, personaOperation{
			method: http.MethodGet, path: "/os-migrations?project_id=" + sandbox.projectID, version: "2.80",
		})

		require.Equal(t, http.StatusOK, status, "%s", listed)
		assert.Equal(t, level != levelAdmin, strings.Contains(listed, `"source_compute":null`), "%d: %s", level, listed)
	}
	for _, operation := range sandbox.operations {
		if operation.method == http.MethodGet {
			operation.method = http.MethodHead
			status, _ := sandbox.call(t, levelReader, operation)

			assert.Equal(t, http.StatusNotFound, status, "HEAD %s", operation.path)
		}
	}
}
