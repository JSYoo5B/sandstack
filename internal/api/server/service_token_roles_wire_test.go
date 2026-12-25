package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sendWithServiceToken(
	t *testing.T, instance *httptest.Server, method, target, body, token, serviceToken string, want int,
) map[string]any {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.68"}
	if serviceToken != "" {
		headers["X-Service-Token"] = serviceToken
	}
	status, _, data := request(t, instance, method, target, body, headers)
	require.Equal(t, want, status, "%s %s: %s", method, target, data)
	var decoded map[string]any
	if len(data) > 0 {
		require.NoError(t, json.Unmarshal(data, &decoded), "%s", data)
	}
	return decoded
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
func TestNeutronServiceTokenLetsAMemberManageDevicePortsWire(t *testing.T) {
	instance := startServer(t, "")
	projectID := tokenProjectID(t, authenticate(t, instance))
	member := imagePolicyToken(t, instance, projectID, "member")
	reader := imagePolicyToken(t, instance, projectID, "reader")
	service := imagePolicyToken(t, instance, projectID, "service")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, member)
	devicePort := `{"port":{"network_id":"` + network + `","device_id":"server","device_owner":"compute:nova"}}`
	send := func(method, target, body, token, serviceToken string, want int) map[string]any {
		t.Helper()
		return sendWithServiceToken(t, instance, method, target, body, token, serviceToken, want)
	}

	send(http.MethodPost, portsPath, devicePort, member, "", http.StatusForbidden)
	send(http.MethodPost, portsPath, devicePort, reader, service, http.StatusForbidden)
	send(http.MethodPost, portsPath, devicePort, member, member, http.StatusUnauthorized)
	created := send(http.MethodPost, portsPath, devicePort, member, service, http.StatusCreated)["port"].(map[string]any)
	port := portsPath + "/" + created["id"].(string)
	send(http.MethodPut, port, `{"port":{"device_id":"other"}}`, member, "", http.StatusForbidden)
	updated := send(http.MethodPut, port, `{"port":{"device_id":"other"}}`, member, service, http.StatusOK)
	send(http.MethodDelete, port, "", member, "", http.StatusForbidden)
	send(http.MethodDelete, port, "", member, service, http.StatusNoContent)

	assert.Equal(t, "compute:nova", created["device_owner"])
	assert.Equal(t, "other", updated["port"].(map[string]any)["device_id"])
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2591-L2664
func TestCinderServiceTokenRemovesAttachmentsThatNovaUsesWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	service := imagePolicyToken(t, w.instance, path.Base(w.project), "service")
	server := computePath + "/servers/" + fixtureServerID
	send := func(method, target, body, token, serviceToken string, want int) map[string]any {
		t.Helper()
		return sendWithServiceToken(t, w.instance, method, target, body, token, serviceToken, want)
	}
	attached := func() (string, string) {
		t.Helper()
		volume := w.create(`"size":1`)
		send(http.MethodPost, server+"/os-volume_attachments",
			`{"volumeAttachment":{"volumeId":"`+volume+`"}}`, w.token, "", http.StatusOK)
		listed := send(http.MethodGet, w.project+"/attachments?volume_id="+volume, "", w.token, "", http.StatusOK)
		return volume, listed["attachments"].([]any)[0].(map[string]any)["id"].(string)
	}

	for name, removal := range map[string]func(volume, attachment, serviceToken string, refused bool){
		"attachment delete": func(_, attachment, serviceToken string, refused bool) {
			want := http.StatusOK
			if refused {
				want = http.StatusConflict
			}
			send(http.MethodDelete, w.project+"/attachments/"+attachment, "", w.token, serviceToken, want)
		},
		"os-detach": func(volume, attachment, serviceToken string, refused bool) {
			want := http.StatusAccepted
			if refused {
				want = http.StatusConflict
			}
			send(http.MethodPost, w.project+"/volumes/"+volume+"/action",
				`{"os-detach":{"attachment_id":"`+attachment+`"}}`, w.token, serviceToken, want)
		},
		"os-force_detach": func(volume, _, serviceToken string, refused bool) {
			want := http.StatusAccepted
			if refused {
				want = http.StatusConflict
			}
			send(http.MethodPost, w.adminProject+"/volumes/"+volume+"/action",
				`{"os-force_detach":{}}`, w.admin, serviceToken, want)
		},
	} {
		t.Run(name, func(t *testing.T) {
			volume, attachment := attached()

			removal(volume, attachment, "", true)
			send(http.MethodPost, w.project+"/volumes/"+volume+"/action",
				`{"os-terminate_connection":{"connector":{}}}`, w.token, "", http.StatusConflict)
			send(http.MethodPost, w.project+"/volumes/"+volume+"/action",
				`{"os-terminate_connection":{"connector":{}}}`, w.token, service, http.StatusAccepted)
			assert.Equal(t, "in-use", w.volume(volume)["status"])
			removal(volume, attachment, service, false)

			assert.Equal(t, "available", w.volume(volume)["status"])
			assert.Empty(t, w.volume(volume)["attachments"])
			// Nova is not told, so it still lists the volume and cannot detach it.
			send(http.MethodGet, server+"/os-volume_attachments/"+volume, "", w.token, "", http.StatusOK)
			send(http.MethodDelete, server+"/os-volume_attachments/"+volume, "", w.token, "", http.StatusBadRequest)
		})
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1508-L1552
func TestCinderServiceTokenDetachNamesOneOfSeveralAttachmentsWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	service := imagePolicyToken(t, w.instance, path.Base(w.project), "service")
	send := func(target, body, token, serviceToken string, want int) map[string]any {
		t.Helper()
		return sendWithServiceToken(t, w.instance, http.MethodPost, target, body, token, serviceToken, want)
	}
	send(w.adminProject+"/types", `{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`,
		w.admin, "", http.StatusOK)
	volume := w.create(`"size":1,"volume_type":"shared"`)
	action := w.project + "/volumes/" + volume + "/action"
	for _, server := range []string{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"} {
		attachment := send(w.project+"/attachments", `{"attachment":{"volume_uuid":"`+volume+
			`","instance_uuid":"`+server+`","connector":{"host":"h"}}}`, w.token, "", http.StatusOK)
		send(w.project+"/attachments/"+attachment["attachment"].(map[string]any)["id"].(string)+"/action",
			`{"os-complete":null}`, w.token, "", http.StatusNoContent)
	}

	send(action, `{"os-detach":{}}`, w.token, "", http.StatusConflict)
	ambiguous := send(action, `{"os-detach":{}}`, w.token, service, http.StatusBadRequest)
	send(action, `{"os-detach":{"attachment_id":"33333333-3333-4333-8333-333333333333"}}`,
		w.token, "", http.StatusConflict)
	send(action, `{"os-detach":{"attachment_id":"33333333-3333-4333-8333-333333333333"}}`,
		w.token, service, http.StatusAccepted)

	assert.Equal(t, "Error detaching volume - InvalidVolume: Invalid volume: Detach volume failed: "+
		"More than one attachment, but no attachment_id provided.",
		ambiguous["badRequest"].(map[string]any)["message"])
	assert.Len(t, w.volume(volume)["attachments"], 2)
	assert.Equal(t, "in-use", w.volume(volume)["status"])
}
