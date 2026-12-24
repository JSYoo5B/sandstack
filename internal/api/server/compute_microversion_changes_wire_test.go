package server_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decodeComputeObject(t *testing.T, body []byte, envelope string) map[string]json.RawMessage {
	t.Helper()
	var decoded map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
	require.Contains(t, decoded, envelope)
	return decoded[envelope]
}

func selfSignedCertificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "sandstack"},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Unix(0, 0).Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	sum := sha1.Sum(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = hex.EncodeToString([]byte{b})
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), strings.Join(parts, ":")
}

func attachFixtureVolume(t *testing.T, instance *httptest.Server, token, serverID, version string) (int, []byte) {
	t.Helper()
	status, _, body := computeVersionCall(t, instance, token, version, http.MethodPost,
		"/servers/"+serverID+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	return status, body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L35-L224
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L44-L86
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/keypairs.py#L19-L74
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/crypto.py#L84-L97
func TestComputeKeyPairMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	certificate, fingerprint := selfSignedCertificate(t)

	for _, test := range []struct {
		name         string
		version      string
		createStatus int
		deleteStatus int
		typed        bool
	}{
		{"before key pair types", "2.1", http.StatusOK, http.StatusAccepted, false},
		{"key pair types", "2.2", http.StatusCreated, http.StatusNoContent, true},
		{"latest", "latest", http.StatusCreated, http.StatusNoContent, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			name := "key-" + strings.ReplaceAll(test.version, ".", "-")
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodPost, "/os-keypairs",
				`{"keypair":{"name":"`+name+`","public_key":"`+novaImportedKey+`"}}`)
			require.Equal(t, test.createStatus, status, "%s", body)
			created := decodeComputeObject(t, body, "keypair")
			_, listBody := listKeyPairsAt(t, instance, member, test.version, "")
			status, _, showBody := computeVersionCall(t, instance, member, test.version, http.MethodGet,
				"/os-keypairs/"+name, "")
			require.Equal(t, http.StatusOK, status, "%s", showBody)
			shown := decodeComputeObject(t, showBody, "keypair")
			deleteStatus, _, deleteBody := computeVersionCall(t, instance, member, test.version, http.MethodDelete,
				"/os-keypairs/"+name, "")

			if test.typed {
				assert.JSONEq(t, `"ssh"`, string(created["type"]))
				assert.JSONEq(t, `"ssh"`, string(shown["type"]))
				assert.Contains(t, listBody, `"type":"ssh"`)
			} else {
				assert.NotContains(t, created, "type")
				assert.NotContains(t, shown, "type")
				assert.NotContains(t, listBody, `"type"`)
			}
			assert.Equal(t, test.deleteStatus, deleteStatus, "%s", deleteBody)
			assert.Empty(t, deleteBody)
		})
	}

	for _, test := range []struct {
		name    string
		version string
		body    string
	}{
		{"type before 2.2", "2.1", `{"keypair":{"name":"typed","type":"ssh"}}`},
		{"unknown type", "2.2", `{"keypair":{"name":"typed","type":"rsa"}}`},
		{"user before 2.10", "2.9", `{"keypair":{"name":"owned","user_id":"other-user"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, test.version, http.MethodPost,
				"/os-keypairs", test.body)

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, member, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"cert","type":"x509","public_key":`+strconv.Quote(certificate)+`}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	imported := decodeComputeObject(t, body, "keypair")
	assert.JSONEq(t, `"x509"`, string(imported["type"]))
	assert.JSONEq(t, strconv.Quote(fingerprint), string(imported["fingerprint"]))
	assert.JSONEq(t, strconv.Quote(certificate), string(imported["public_key"]))
	assert.NotContains(t, imported, "private_key")
	status, headers, body := computeVersionCall(t, instance, member, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"bad-cert","type":"x509","public_key":"`+novaImportedKey+`"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	status, headers, body = computeVersionCall(t, instance, member, "2.2", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"generated-cert","type":"x509"}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)

	status, _, body = computeVersionCall(t, instance, admin, "2.10", http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"delegated","user_id":"other-user","public_key":"`+novaImportedKey+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, `"other-user"`, string(decodeComputeObject(t, body, "keypair")["user_id"]))
	_, delegated := listKeyPairsAt(t, instance, admin, "2.10", "?user_id=other-user")
	assert.Contains(t, delegated, `"name":"delegated"`)
	_, ignored := listKeyPairsAt(t, instance, admin, "2.9", "?user_id=other-user")
	assert.NotContains(t, ignored, `"name":"delegated"`)
	status, _, body = computeVersionCall(t, instance, admin, "2.10", http.MethodGet,
		"/os-keypairs/delegated?user_id=other-user", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `"other-user"`, string(decodeComputeObject(t, body, "keypair")["user_id"]))

	for _, test := range []struct {
		method, path, body, rule string
	}{
		{http.MethodPost, "/os-keypairs",
			`{"keypair":{"name":"stolen","user_id":"other-user","public_key":"` + novaImportedKey + `"}}`,
			"os_compute_api:os-keypairs:create"},
		{http.MethodGet, "/os-keypairs?user_id=other-user", "", "os_compute_api:os-keypairs:index"},
		{http.MethodGet, "/os-keypairs/delegated?user_id=other-user", "", "os_compute_api:os-keypairs:show"},
		{http.MethodDelete, "/os-keypairs/delegated?user_id=other-user", "", "os_compute_api:os-keypairs:delete"},
	} {
		t.Run("member "+test.method+" "+test.path, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.10", test.method, test.path, test.body)

			requireNovaPolicyRefusal(t, test.rule, status, headers, body)
		})
	}

	status, _, body = computeVersionCall(t, instance, admin, "2.10", http.MethodDelete,
		"/os-keypairs/delegated?user_id=other-user", "")
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	status, headers, body = computeVersionCall(t, instance, admin, "2.10", http.MethodGet,
		"/os-keypairs/delegated?user_id=other-user", "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Keypair delegated not found for user other-user",
		status, headers, body)
}

func listKeyPairsAt(t *testing.T, instance *httptest.Server, token, version, query string) (int, string) {
	t.Helper()
	status, _, body := computeVersionCall(t, instance, token, version, http.MethodGet, "/os-keypairs"+query, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	return status, string(body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L434
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L767-L781
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6277-L6294
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L307-L340
func TestComputeServerViewMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, body := attachFixtureVolume(t, instance, member, fixtureServerID, "2.1")
	require.Equal(t, http.StatusOK, status, "%s", body)
	extended := []string{
		"OS-EXT-SRV-ATTR:hostname", "OS-EXT-SRV-ATTR:kernel_id", "OS-EXT-SRV-ATTR:launch_index",
		"OS-EXT-SRV-ATTR:ramdisk_id", "OS-EXT-SRV-ATTR:reservation_id", "OS-EXT-SRV-ATTR:root_device_name",
		"OS-EXT-SRV-ATTR:user_data",
	}
	show := func(token, version string) map[string]json.RawMessage {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodGet,
			"/servers/"+fixtureServerID, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return decodeComputeObject(t, body, "server")
	}
	detail := func(token, version string) map[string]json.RawMessage {
		t.Helper()
		path := "/servers/detail"
		if token == admin {
			path += "?all_tenants=1"
		}
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		servers := listedServerFields(t, body)
		require.Len(t, servers, 1)
		return servers[0]
	}

	for _, test := range []struct {
		name       string
		token      string
		version    string
		extended   bool
		volumes    string
		locked     bool
		hostStatus bool
		described  bool
	}{
		{"member at 2.1", member, "2.1", false, `[{"id":"` + fixtureVolumeID + `"}]`, false, false, false},
		{"admin at 2.2", admin, "2.2", false, `[{"id":"` + fixtureVolumeID + `"}]`, false, false, false},
		{"admin at 2.3", admin, "2.3", true,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, false, false, false},
		{"member at 2.3", member, "2.3", false,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, false, false, false},
		{"member at 2.9", member, "2.9", false,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, false, false},
		{"admin at 2.15", admin, "2.15", true,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, false, false},
		{"admin at 2.16", admin, "2.16", true,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, true, false},
		{"member at 2.16", member, "2.16", false,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, false, false},
		{"member at 2.19", member, "2.19", false,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, false, true},
		{"admin at latest", admin, "latest", true,
			`[{"id":"` + fixtureVolumeID + `","delete_on_termination":false}]`, true, true, true},
	} {
		for name, read := range map[string]func(string, string) map[string]json.RawMessage{
			"show": show, "detail": detail,
		} {
			t.Run(test.name+" "+name, func(t *testing.T) {
				fields := read(test.token, test.version)

				assert.JSONEq(t, test.volumes, string(fields["os-extended-volumes:volumes_attached"]))
				for _, key := range extended {
					if test.extended {
						assert.Contains(t, fields, key)
					} else {
						assert.NotContains(t, fields, key)
					}
				}
				if test.extended {
					assert.JSONEq(t, `"fixture-server"`, string(fields["OS-EXT-SRV-ATTR:hostname"]))
					assert.JSONEq(t, `""`, string(fields["OS-EXT-SRV-ATTR:kernel_id"]))
					assert.JSONEq(t, `""`, string(fields["OS-EXT-SRV-ATTR:ramdisk_id"]))
					assert.JSONEq(t, `0`, string(fields["OS-EXT-SRV-ATTR:launch_index"]))
					assert.Regexp(t, `^"r-[0-9a-z]{8}"$`, string(fields["OS-EXT-SRV-ATTR:reservation_id"]))
					assert.JSONEq(t, `"/dev/vda"`, string(fields["OS-EXT-SRV-ATTR:root_device_name"]))
					assert.JSONEq(t, `null`, string(fields["OS-EXT-SRV-ATTR:user_data"]))
				}
				if test.locked {
					assert.JSONEq(t, `false`, string(fields["locked"]))
				} else {
					assert.NotContains(t, fields, "locked")
				}
				if test.hostStatus {
					assert.JSONEq(t, `"UP"`, string(fields["host_status"]))
				} else {
					assert.NotContains(t, fields, "host_status")
				}
				if test.described {
					assert.JSONEq(t, `null`, string(fields["description"]))
				} else {
					assert.NotContains(t, fields, "description")
				}
			})
		}
	}

	baseline, err := json.Marshal(show(member, ""))
	require.NoError(t, err)
	explicit, err := json.Marshal(show(member, "2.1"))
	require.NoError(t, err)
	assert.JSONEq(t, string(baseline), string(explicit))

	status, _, body = computeVersionCall(t, instance, member, "2.9", http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.JSONEq(t, `true`, string(show(member, "2.9")["locked"]))
	assert.JSONEq(t, `true`, string(detail(member, "2.9")["locked"]))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L716-L726
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L977-L1075
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1263-L1429
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L336-L341
func TestComputeServerDescriptionWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	description := func(version string) json.RawMessage {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, member, version, http.MethodGet, server, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return decodeComputeObject(t, body, "server")["description"]
	}

	for _, test := range []struct {
		name    string
		version string
		body    string
	}{
		{"description before 2.19", "2.18", `{"server":{"description":"web"}}`},
		{"description too long", "2.19", `{"server":{"description":"` + strings.Repeat("d", 256) + `"}}`},
		{"control character", "2.19", `{"server":{"description":"a\u0007b"}}`},
		{"number", "2.19", `{"server":{"description":1}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, test.version, http.MethodPut, server,
				test.body)

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, member, "2.18", http.MethodPut, server,
		`{"server":{"name":"renamed"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	updated := decodeComputeObject(t, body, "server")
	assert.JSONEq(t, `false`, string(updated["locked"]))
	assert.NotContains(t, updated, "description")

	status, _, body = computeVersionCall(t, instance, member, "2.19", http.MethodPut, server,
		`{"server":{"description":"spaced  description "}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	updated = decodeComputeObject(t, body, "server")
	assert.JSONEq(t, `"spaced  description "`, string(updated["description"]))
	assert.JSONEq(t, `"renamed"`, string(updated["name"]))
	assert.JSONEq(t, `false`, string(updated["locked"]))
	assert.JSONEq(t, `"spaced  description "`, string(description("2.19")))

	status, _, body = computeVersionCall(t, instance, member, "2.19", http.MethodPut, server,
		`{"server":{"description":null}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `null`, string(decodeComputeObject(t, body, "server")["description"]))

	status, headers, body := computeVersionCall(t, instance, member, "2.18", http.MethodPost, server+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`","description":"rebuilt"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for field/attribute rebuild. Value: {'imageRef': '"+fixtureImageID+
			"', 'description': 'rebuilt'}. Additional properties are not allowed ('description' was unexpected)", status, headers, body)
	status, _, body = computeVersionCall(t, instance, member, "2.19", http.MethodPost, server+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`","description":"rebuilt"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	rebuilt := decodeComputeObject(t, body, "server")
	assert.JSONEq(t, `"rebuilt"`, string(rebuilt["description"]))
	assert.JSONEq(t, `false`, string(rebuilt["locked"]))
	assert.JSONEq(t, `"rebuilt"`, string(description("2.19")))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L98-L131
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L22-L59
func TestComputeServerGroupMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)

	for _, test := range []struct {
		version string
		policy  string
		owned   bool
	}{
		{"2.12", "affinity", false},
		{"2.13", "anti-affinity", true},
		{"2.15", "soft-affinity", true},
		{"2.15", "soft-anti-affinity", true},
	} {
		t.Run(test.version+" "+test.policy, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodPost,
				"/os-server-groups", `{"server_group":{"name":"group","policies":["`+test.policy+`"]}}`)
			require.Equal(t, http.StatusOK, status, "%s", body)
			created := decodeComputeObject(t, body, "server_group")
			var id string
			require.NoError(t, json.Unmarshal(created["id"], &id))
			status, _, shownBody := computeVersionCall(t, instance, member, test.version, http.MethodGet,
				"/os-server-groups/"+id, "")
			require.Equal(t, http.StatusOK, status, "%s", shownBody)
			shown := decodeComputeObject(t, shownBody, "server_group")

			assert.JSONEq(t, `["`+test.policy+`"]`, string(created["policies"]))
			for _, fields := range []map[string]json.RawMessage{created, shown} {
				if test.owned {
					assert.JSONEq(t, strconv.Quote(projectID), string(fields["project_id"]))
					assert.Contains(t, fields, "user_id")
				} else {
					assert.NotContains(t, fields, "project_id")
					assert.NotContains(t, fields, "user_id")
				}
			}
		})
	}

	status, headers, body := computeVersionCall(t, instance, member, "2.14", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"group","policies":["soft-affinity"]}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid input for field/attribute 0. "+
		"Value: soft-affinity. 'soft-affinity' is not one of ['anti-affinity', 'affinity']", status, headers, body)
	status, headers, body = computeVersionCall(t, instance, member, "2.15", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"group","policies":["random"]}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid input for field/attribute 0. "+
		"Value: random. 'random' is not one of ['anti-affinity', 'affinity', 'soft-anti-affinity', "+
		"'soft-affinity']", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1564-L1584
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2901-L2911
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/vm_states.py#L76
func TestComputeTriggerCrashDumpWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	action := "/servers/" + fixtureServerID + "/action"

	status, headers, body := computeVersionCall(t, instance, member, "2.16", http.MethodPost, action,
		`{"trigger_crash_dump":null}`)
	requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
	status, headers, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action,
		`{"trigger_crash_dump":{}}`)
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)

	status, headers, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action,
		`{"trigger_crash_dump":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	requireComputeVersion(t, "2.17", headers)
	status, _, body = computeVersionCall(t, instance, member, "2.17", http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"trigger_crash_dump"`)

	status, _, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action, `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, headers, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action,
		`{"trigger_crash_dump":null}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'trigger_crash_dump' instance "+fixtureServerID+" while it is in vm_state stopped",
		status, headers, body)

	status, _, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action, `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, headers, body = computeVersionCall(t, instance, member, "2.17", http.MethodPost, action,
		`{"trigger_crash_dump":null}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest", "Instance "+fixtureServerID+" is locked",
		status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1497-L1526
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3456-L3476
func TestComputeIPv6FilterWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	status, headers, body := computeVersionCall(t, instance, member, "2.4", http.MethodGet, "/servers?ip6=fd00", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotEmpty(t, decodeComputeList(t, body, "servers"))
	status, headers, body = computeVersionCall(t, instance, member, "2.5", http.MethodGet, "/servers?ip6=(", "")
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for query parameters ip6. Value: (. '(' is not a 'regex'", status, headers, body)

	status, _, body = computeVersionCall(t, instance, member, "2.5", http.MethodGet, "/servers?ip6=fd00", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"servers":[]}`, string(body))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L79-L89
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L204-L222
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5349-L5400
func TestComputeShelvedOffloadedVolumeAttachWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "shelved", fixtureImageID)
	token := clients.compute.ProviderClient.Token()
	status, _, body := computeVersionCall(t, instance, token, "2.20", http.MethodPost,
		"/servers/"+serverID+"/action", `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")

	status, body = attachFixtureVolume(t, instance, token, serverID, "2.19")
	require.Equal(t, http.StatusConflict, status, "%s", body)

	status, body = attachFixtureVolume(t, instance, token, serverID, "2.20")
	require.Equal(t, http.StatusOK, status, "%s", body)
	attachment := decodeComputeObject(t, body, "volumeAttachment")
	assert.JSONEq(t, strconv.Quote(fixtureVolumeID), string(attachment["volumeId"]))
	assert.JSONEq(t, strconv.Quote(serverID), string(attachment["serverId"]))

	status, _, body = computeVersionCall(t, instance, token, "2.20", http.MethodDelete,
		"/servers/"+serverID+"/os-volume_attachments/"+fixtureVolumeID, "")
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L75-L80
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2606-L2652
func TestComputeDeletedServerActionsWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	actions := "/servers/" + fixtureServerID + "/os-instance-actions"
	status, headers, body := computeVersionCall(t, instance, member, "2.21", http.MethodDelete,
		"/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	deleteRequest := headers.Get("X-Openstack-Request-Id")

	for _, test := range []struct {
		version string
		visible bool
	}{
		{"2.20", false},
		{"2.21", true},
		{"latest", true},
	} {
		t.Run(test.version, func(t *testing.T) {
			listStatus, listHeaders, listBody := computeVersionCall(t, instance, member, test.version,
				http.MethodGet, actions, "")
			showStatus, showHeaders, showBody := computeVersionCall(t, instance, member, test.version,
				http.MethodGet, actions+"/"+deleteRequest, "")

			if !test.visible {
				requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
					"Instance "+fixtureServerID+" could not be found.", listStatus, listHeaders, listBody)
				requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
					"Instance "+fixtureServerID+" could not be found.", showStatus, showHeaders, showBody)
				return
			}
			require.Equal(t, http.StatusOK, listStatus, "%s", listBody)
			var listed struct {
				Actions []struct {
					Action    string `json:"action"`
					RequestID string `json:"request_id"`
				} `json:"instanceActions"`
			}
			require.NoError(t, json.Unmarshal(listBody, &listed))
			require.NotEmpty(t, listed.Actions)
			assert.Equal(t, "delete", listed.Actions[0].Action)
			assert.Equal(t, deleteRequest, listed.Actions[0].RequestID)
			require.Equal(t, http.StatusOK, showStatus, "%s", showBody)
			assert.JSONEq(t, `"delete"`, string(decodeComputeObject(t, showBody, "instanceAction")["action"]))
		})
	}

	status, headers, body = computeVersionCall(t, instance, member, "2.21", http.MethodGet,
		"/servers/"+fixtureServerID, "")
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+fixtureServerID+" could not be found.", status, headers, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L250-L301
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L416-L425
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L577-L590
func TestComputeCreateNetworkMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	create := func(version, fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, version, http.MethodPost, "/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1"`+fields+`}}`)
	}
	tagged := `,"networks":[{"uuid":"` + fixtureNetworkID + `","tag":"nic1"}]`
	malformed := `,"networks":[{"uuid":"not-a-uuid"}]`

	for _, test := range []struct {
		name    string
		version string
		fields  string
		status  int
		message string
	}{
		{"network tag before 2.32", "2.31", tagged, http.StatusBadRequest, "Invalid input for field/attribute 0. Value: {'uuid': '" + fixtureNetworkID + "', 'tag': 'nic1'}. " +
			"Additional properties are not allowed ('tag' was unexpected)"},
		{"network tag at 2.32", "2.32", tagged, http.StatusAccepted, ""},
		{"network tag at 2.36", "2.36", tagged, http.StatusAccepted, ""},
		{"network tag at 2.37", "2.37", tagged, http.StatusBadRequest, "Invalid input for field/attribute networks. Value: [{'uuid': '" + fixtureNetworkID + "', 'tag': 'nic1'}]. [{'uuid': '" + fixtureNetworkID + "', 'tag': 'nic1'}] is not valid under any of the given schemas"},
		{"network tag at 2.41", "2.41", tagged, http.StatusBadRequest, "Invalid input for field/attribute networks. Value: [{'uuid': '" + fixtureNetworkID + "', 'tag': 'nic1'}]. [{'uuid': '" + fixtureNetworkID + "', 'tag': 'nic1'}] is not valid under any of the given schemas"},
		{"network tag at 2.42", "2.42", tagged, http.StatusAccepted, ""},
		{"invalid network tag at 2.42", "2.42", `,"networks":[{"uuid":"` + fixtureNetworkID + `","tag":"a,b"}]`,
			http.StatusBadRequest, "Invalid input for field/attribute networks. Value: [{'uuid': '" + fixtureNetworkID + "', 'tag': 'a,b'}]. [{'uuid': '" + fixtureNetworkID + "', 'tag': 'a,b'}] is not valid under any of the given schemas"},
		{"invalid network tag", "2.32", `,"networks":[{"uuid":"` + fixtureNetworkID + `","tag":"a/b"}]`,
			http.StatusBadRequest, "Invalid input for field/attribute tag. Value: a/b. 'a/b' does not match '^[^,/]*$'"},
		{"omitted networks before 2.37", "2.36", "", http.StatusAccepted, ""},
		{"omitted networks at 2.37", "2.37", "", http.StatusBadRequest, "Invalid input for field/attribute server. Value: {'name': 'web', 'imageRef': '" + fixtureImageID +
			"', 'flavorRef': '1'}. 'networks' is a required property"},
		{"auto before 2.37", "2.36", `,"networks":"auto"`, http.StatusBadRequest,
			"Invalid input for field/attribute networks. Value: auto. 'auto' is not of type 'array'"},
		{"unknown allocation", "2.37", `,"networks":"all"`, http.StatusBadRequest,
			"Invalid input for field/attribute networks. Value: all. 'all' is not valid under any of the given schemas"},
		{"null networks", "2.37", `,"networks":null`, http.StatusBadRequest, "Invalid input for field/attribute networks. Value: None. None is not valid under any of the given schemas"},
		{"malformed uuid before 2.37", "2.36", malformed, http.StatusBadRequest,
			"Bad networks format: network uuid is not in proper format (not-a-uuid)"},
		{"malformed uuid at 2.37", "2.37", malformed, http.StatusBadRequest, "Invalid input for field/attribute networks. Value: [{'uuid': 'not-a-uuid'}]. [{'uuid': 'not-a-uuid'}] is not valid under any of the given schemas"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := create(test.version, test.fields)

			if test.message != "" {
				requireNovaMessage(t, test.status, "badRequest", test.message, status, headers, body)
				return
			}
			assert.Equal(t, test.status, status, "%s", body)
		})
	}

	for _, test := range []struct {
		allocation string
		addressed  bool
	}{
		{"auto", true},
		{"none", false},
	} {
		t.Run("networks "+test.allocation, func(t *testing.T) {
			status, _, body := create("2.37", `,"networks":"`+test.allocation+`"`)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var serverID string
			require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["id"], &serverID))
			waitForServer(t, clients.compute, serverID, "ACTIVE")

			status, _, body = computeVersionCall(t, instance, token, "2.37", http.MethodGet, "/servers/"+serverID, "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			addresses := string(decodeComputeObject(t, body, "server")["addresses"])
			if test.addressed {
				assert.Contains(t, addresses, `"addr":"10.20.0.`)
			} else {
				assert.JSONEq(t, `{}`, addresses)
			}
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L250-L326
func TestComputeCreateBlockDeviceTagWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	rootID := createBootableVolume(t, instance, clients.volume)
	devices := `"block_device_mapping_v2":[{"source_type":"volume",` +
		`"destination_type":"volume","uuid":"` + rootID + `","boot_index":0,"tag":"root"}]`
	body := `{"server":{"name":"web","flavorRef":"1",` + devices + `}}`
	allocated := `{"server":{"name":"web","flavorRef":"1","networks":"none",` + devices + `}}`

	for version, request := range map[string]string{"2.31": body, "2.33": body, "2.41": allocated} {
		t.Run(version, func(t *testing.T) {
			status, headers, data := computeVersionCall(t, instance, member, version, http.MethodPost, "/servers",
				request)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest",
				"Invalid input for field/attribute 0. Value: {'source_type': 'volume', 'destination_type': 'volume', "+
					"'uuid': '"+rootID+"', 'boot_index': 0, 'tag': 'root'}. "+
					"Additional properties are not allowed ('tag' was unexpected)", status, headers, data)
		})
	}

	for version, request := range map[string]string{"2.32": body, "2.42": allocated} {
		t.Run(version, func(t *testing.T) {
			status, _, data := computeVersionCall(t, instance, member, version, http.MethodPost, "/servers", request)

			require.Equal(t, http.StatusAccepted, status, "%s", data)
			var serverID string
			require.NoError(t, json.Unmarshal(decodeComputeObject(t, data, "server")["id"], &serverID))
			waitForServer(t, clients.compute, serverID, "ACTIVE")
			status, _, data = computeVersionCall(t, instance, member, version, http.MethodDelete,
				"/servers/"+serverID, "")
			require.Equal(t, http.StatusNoContent, status, "%s", data)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L177-L224
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/keypair.py#L37-L58
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L388-L445
func TestComputeKeyPairPagingWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		status, _, body := computeVersionCall(t, instance, member, "2.35", http.MethodPost, "/os-keypairs",
			`{"keypair":{"name":"`+name+`","public_key":"`+novaImportedKey+`"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", body)
	}
	names := func(body []byte) []string {
		t.Helper()
		var listed struct {
			KeyPairs []struct {
				KeyPair struct {
					Name string `json:"name"`
				} `json:"keypair"`
			} `json:"keypairs"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		result := make([]string, len(listed.KeyPairs))
		for i, item := range listed.KeyPairs {
			result[i] = item.KeyPair.Name
		}
		return result
	}
	next := instance.URL + computePath + "/os-keypairs?limit=2&marker=bravo"

	for _, test := range []struct {
		name    string
		version string
		query   string
		want    []string
		links   string
	}{
		{"paging ignored before 2.35", "2.34", "?limit=1&marker=alpha", []string{"alpha", "bravo", "charlie"}, ""},
		{"first page", "2.35", "?limit=2", []string{"alpha", "bravo"},
			`[{"rel":"next","href":"` + next + `"}]`},
		{"after marker", "2.35", "?limit=2&marker=bravo", []string{"charlie"}, ""},
		{"last limit wins", "2.35", "?limit=1&limit=2", []string{"alpha", "bravo"},
			`[{"rel":"next","href":"` + next + `"}]`},
		{"zero limit", "2.35", "?limit=0", []string{}, ""},
		{"no limit", "2.35", "", []string{"alpha", "bravo", "charlie"}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodGet,
				"/os-keypairs"+test.query, "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Equal(t, test.want, names(body))
			links := decodeComputeLinks(t, body)
			if test.links == "" {
				assert.Nil(t, links)
			} else {
				assert.JSONEq(t, test.links, string(links))
			}
		})
	}

	for _, test := range []struct {
		query   string
		message string
	}{
		{"?marker=delta", "Marker delta could not be found."},
		{"?marker=", "Marker  could not be found."},
		{"?limit=-1", "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"?limit=a", "Invalid input for query parameters limit. Value: a. 'a' does not match '^[0-9]*$'"},
	} {
		t.Run(test.query, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.35", http.MethodGet,
				"/os-keypairs"+test.query, "")

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}
}

func decodeComputeLinks(t *testing.T, body []byte) json.RawMessage {
	t.Helper()
	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &decoded))
	return decoded["keypairs_links"]
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L30-L61
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/limits.py#L58-L93
func TestComputeLimitsMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	network := []string{
		"maxTotalFloatingIps", "maxSecurityGroups", "maxSecurityGroupRules", "totalFloatingIpsUsed",
		"totalSecurityGroupsUsed",
	}

	for _, test := range []struct {
		version   string
		network   bool
		imageMeta bool
	}{
		{"2.35", true, true},
		{"2.36", false, true},
		{"2.38", false, true},
		{"2.39", false, false},
	} {
		t.Run(test.version, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodGet, "/limits", "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			var decoded struct {
				Limits struct {
					Absolute map[string]json.RawMessage `json:"absolute"`
				} `json:"limits"`
			}
			require.NoError(t, json.Unmarshal(body, &decoded))
			absolute := decoded.Limits.Absolute
			for _, key := range network {
				if test.network {
					assert.Contains(t, absolute, key)
				} else {
					assert.NotContains(t, absolute, key)
				}
			}
			if test.imageMeta {
				assert.JSONEq(t, `128`, string(absolute["maxImageMeta"]))
			} else {
				assert.NotContains(t, absolute, "maxImageMeta")
			}
			for _, key := range []string{"maxTotalInstances", "maxServerMeta", "totalInstancesUsed"} {
				assert.Contains(t, absolute, key)
			}
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L211-L225
func TestComputeInvalidStatusFilterWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	for _, test := range []struct {
		version string
		path    string
	}{
		{"2.37", "/servers?status=bogus"},
		{"2.37", "/servers/detail?status=bogus"},
	} {
		t.Run(test.version+" "+test.path, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, http.MethodGet, test.path, "")

			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.JSONEq(t, `{"servers":[]}`, string(body))
		})
	}
	for _, path := range []string{"/servers?status=bogus", "/servers/detail?status=bogus",
		"/servers?status=confirming_resize", "/servers?status=unknown"} {
		t.Run("2.38 "+path, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, "2.38", http.MethodGet, path, "")

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid status value", status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, member, "2.38", http.MethodGet, "/servers?status=active", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, listedServerIDs(t, body), fixtureServerID)
}

// From 2.39 only Glance's property quota limits the metadata, and Nova does not
// catch that refusal.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1440-L1445
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L1008-L1016
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/quota/__init__.py#L101-L124
func TestComputeCreateImageMetadataQuotaWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	items := make([]string, 129)
	for i := range items {
		items[i] = `"key` + strconv.Itoa(i) + `":"value"`
	}
	body := `{"createImage":{"name":"snap","metadata":{` + strings.Join(items, ",") + `}}}`
	action := "/servers/" + fixtureServerID + "/action"

	status, headers, data := computeVersionCall(t, instance, member, "2.38", http.MethodPost, action, body)
	requireNovaMessage(t, http.StatusForbidden, "forbidden", "Image metadata limit exceeded", status, headers, data)

	status, headers, data = computeVersionCall(t, instance, member, "2.39", http.MethodPost, action, body)
	requireNovaMessage(t, http.StatusInternalServerError, "computeFault", "Unexpected API Error. "+
		"Please report this at http://bugs.launchpad.net/nova/ and attach the Nova API log if possible.\n"+
		"<class 'glanceclient.exc.HTTPOverLimit'>", status, headers, data)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1423-L1488
func TestComputeCreateImageResponseWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	action := "/servers/" + fixtureServerID + "/action"

	for _, test := range []struct {
		version string
		located bool
	}{
		{"2.44", true},
		{"2.45", false},
	} {
		t.Run(test.version, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, member, test.version, http.MethodPost, action,
				`{"createImage":{"name":"snap-`+test.version+`"}}`)

			require.Equal(t, http.StatusAccepted, status, "%s", body)
			if test.located {
				assert.Contains(t, headers.Get("Location"), "/image/images/")
				assert.Empty(t, body)
				return
			}
			assert.Empty(t, headers.Get("Location"))
			var created map[string]string
			require.NoError(t, json.Unmarshal(body, &created), "%s", body)
			require.Contains(t, created, "image_id")
			assert.Regexp(t, `^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`, created["image_id"])
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L263-L301
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L652-L673
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L109-L138
func TestComputeEmbeddedFlavorWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := computeVersionCall(t, instance, admin, "", http.MethodPost, "/flavors/1/os-extra_specs",
		`{"extra_specs":{"hw:cpu_policy":"shared"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	server := "/servers/" + fixtureServerID
	embedded := `{"vcpus":1,"ram":512,"disk":1,"ephemeral":0,"swap":0,"original_name":"m1.tiny","extra_specs":{}}`

	for _, test := range []struct {
		name    string
		version string
		method  string
		path    string
		body    string
		list    bool
	}{
		{"show", "2.47", http.MethodGet, server, "", false},
		{"detail", "2.47", http.MethodGet, "/servers/detail", "", true},
		{"update", "2.47", http.MethodPut, server, `{"server":{"name":"renamed"}}`, false},
		{"latest", "latest", http.MethodGet, server, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := computeVersionCall(t, instance, member, test.version, test.method, test.path, test.body)

			require.Equal(t, http.StatusOK, status, "%s", body)
			if test.list {
				var listed struct {
					Servers []map[string]json.RawMessage `json:"servers"`
				}
				require.NoError(t, json.Unmarshal(body, &listed), "%s", body)
				require.NotEmpty(t, listed.Servers)
				assert.JSONEq(t, embedded, string(listed.Servers[0]["flavor"]))
				return
			}
			assert.JSONEq(t, embedded, string(decodeComputeObject(t, body, "server")["flavor"]))
		})
	}

	t.Run("before 2.47", func(t *testing.T) {
		status, _, body := computeVersionCall(t, instance, member, "2.46", http.MethodGet, server, "")

		require.Equal(t, http.StatusOK, status, "%s", body)
		var flavor map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["flavor"], &flavor))
		assert.JSONEq(t, `"1"`, string(flavor["id"]))
		assert.Contains(t, string(flavor["links"]), `/flavors/1"`)
		assert.NotContains(t, flavor, "original_name")
	})

	t.Run("new server copies extra specs", func(t *testing.T) {
		clients := newBootClients(t, instance)
		prepareBootNetwork(t, clients.network)
		serverID := bootImageServer(t, clients.compute, "copied", fixtureImageID)
		token := clients.compute.ProviderClient.Token()

		status, _, body := computeVersionCall(t, instance, token, "2.47", http.MethodGet, "/servers/"+serverID, "")

		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, strings.Replace(embedded, `"extra_specs":{}`, `"extra_specs":{"hw:cpu_policy":"shared"}`, 1),
			string(decodeComputeObject(t, body, "server")["flavor"]))
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L197-L272
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L67
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5376-L5385
func TestComputeTaggedVolumeAttachWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "tagged", fixtureImageID)
	token := clients.compute.ProviderClient.Token()
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	tagged := `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `","tag":"data"}}`

	for _, test := range []struct {
		name    string
		version string
		body    string
	}{
		{"tag before 2.49", "2.48", tagged},
		{"invalid tag", "2.49", `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `","tag":"a/b"}}`},
		{"null tag", "2.49", `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `","tag":null}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, token, test.version, http.MethodPost,
				attachments, test.body)

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, token, "2.49", http.MethodPost, attachments, tagged)
	require.Equal(t, http.StatusOK, status, "%s", body)
	attachment := decodeComputeObject(t, body, "volumeAttachment")
	assert.JSONEq(t, strconv.Quote(fixtureVolumeID), string(attachment["volumeId"]))
	assert.NotContains(t, attachment, "tag")
	status, _, body = computeVersionCall(t, instance, token, "2.49", http.MethodDelete,
		attachments+"/"+fixtureVolumeID, "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, _, body = computeVersionCall(t, instance, token, "2.49", http.MethodPost,
		"/servers/"+serverID+"/action", `{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")
	status, headers, body := computeVersionCall(t, instance, token, "2.49", http.MethodPost, attachments, tagged)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Tagged volume attachment is not supported for shelved-offloaded instances.", status, headers, body)
	status, body = attachFixtureVolume(t, instance, token, serverID, "2.49")
	assert.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L145-L180
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/attach_interfaces.py#L19-L50
func TestComputeTaggedInterfaceAttachWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "tagged", fixtureImageID)
	token := clients.compute.ProviderClient.Token()
	interfaces := "/servers/" + serverID + "/os-interface"
	tagged := `{"interfaceAttachment":{"net_id":"` + fixtureNetworkID + `","tag":"nic2"}}`

	for _, test := range []struct {
		name    string
		version string
		body    string
		message string
	}{
		{"tag before 2.49", "2.48", tagged, "Invalid input for field/attribute interfaceAttachment. Value: {'net_id': '" +
			fixtureNetworkID + "', 'tag': 'nic2'}. Additional properties are not allowed ('tag' was unexpected)"},
		{"invalid tag", "2.49", `{"interfaceAttachment":{"net_id":"` + fixtureNetworkID + `","tag":"a,b"}}`,
			"Invalid input for field/attribute tag. Value: a,b. 'a,b' does not match '^[^,/]*$'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := computeVersionCall(t, instance, token, test.version, http.MethodPost,
				interfaces, test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", test.message, status, headers, body)
		})
	}

	status, _, body := computeVersionCall(t, instance, token, "2.49", http.MethodPost, interfaces, tagged)
	require.Equal(t, http.StatusOK, status, "%s", body)
	attached := decodeComputeObject(t, body, "interfaceAttachment")
	assert.JSONEq(t, strconv.Quote(fixtureNetworkID), string(attached["net_id"]))
	assert.NotContains(t, attached, "tag")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L30-L152
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_classes.py#L19-L39
func TestComputeQuotaClassMicroversionChangesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	classV250 := `"cores":20,"injected_file_content_bytes":10240,"injected_file_path_bytes":255,` +
		`"injected_files":5,"instances":10,"key_pairs":100,"metadata_items":128,"ram":51200,` +
		`"server_group_members":10,"server_groups":10`

	for _, test := range []struct {
		version string
		values  string
	}{
		{"2.49", novaQuotaClassV21},
		{"2.50", classV250},
	} {
		t.Run(test.version, func(t *testing.T) {
			status, _, body := quotaCall(t, instance, admin, http.MethodGet, "/os-quota-class-sets/gold", "",
				test.version)

			requireQuotaBody(t, `{"quota_class_set":{"id":"gold",`+test.values+`}}`, status, body)
		})
	}

	status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-class-sets/gold",
		`{"quota_class_set":{"server_groups":3}}`, "2.50")
	requireQuotaBody(t, `{"quota_class_set":{`+strings.Replace(classV250, `"server_groups":10`, `"server_groups":3`, 1)+
		`}}`, status, body)

	for _, resource := range []string{"fixed_ips", "floating_ips", "security_groups", "security_group_rules"} {
		t.Run(resource, func(t *testing.T) {
			status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-class-sets/gold",
				`{"quota_class_set":{"`+resource+`":1}}`, "2.49")
			require.Equal(t, http.StatusOK, status, "%s", body)

			status, headers, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-class-sets/gold",
				`{"quota_class_set":{"`+resource+`":1}}`, "2.50")

			requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
			assert.Contains(t, string(body), "Additional properties are not allowed ('"+resource+"' was unexpected)")
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L140
func TestComputePasswordStatusFilterWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member, _ := primaryComputeToken(t, instance)
	action := "/servers/" + fixtureServerID + "/action"
	for _, body := range []string{`{"shelve":null}`, `{"os-resetState":{"state":"active"}}`} {
		status, _, response := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, action, body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
	}
	status, _, response := computeVersionCall(t, instance, member, "2.1", http.MethodPost, action,
		`{"changePassword":{"adminPass":"fixture"}}`)
	require.Equal(t, http.StatusInternalServerError, status, "%s", response)

	for _, query := range []string{"status=password", "status=active", "status=password&status=paused",
		"status=reboot&status=active"} {
		status, _, listed := computeVersionCall(t, instance, member, "2.1", http.MethodGet, "/servers?"+query, "")

		require.Equal(t, http.StatusOK, status, "%s", listed)
		assert.Contains(t, listedServerIDs(t, listed), fixtureServerID, query)
	}
}
