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
		"Additional properties are not allowed ('description' was unexpected).", status, headers, body)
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
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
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
	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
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
