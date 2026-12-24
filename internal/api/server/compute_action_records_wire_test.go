package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L6207-L6248
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3950-L3985
func TestNovaExternalEventsReportOnTheNewestActionWire(t *testing.T) {
	server := newActionEventServer(t)

	status, headers, body := externalEventsCall(t, server.instance, server.admin, "2.76", `{"events":[`+
		`{"name":"power-update","server_uuid":"`+server.id+`","tag":"POWER_OFF"},`+
		`{"name":"volume-extended","server_uuid":"`+server.id+`","tag":"volume"}]}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requestID := headers.Get("X-Openstack-Request-Id")

	_, steps := server.steps(t, requestID)
	assert.Equal(t, []actionStep{
		{"compute_extend_volume", "Success", nil},
		{"compute_power_update", "Success", nil},
	}, steps)
	status, _, body = computeCall(t, server.instance, server.admin, http.MethodGet,
		"/servers/"+server.id+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Actions []struct {
			Action    string `json:"action"`
			RequestID string `json:"request_id"`
		} `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Actions, 3)
	assert.Equal(t, "extend_volume", listed.Actions[0].Action)
	assert.Equal(t, "stop", listed.Actions[1].Action)
	assert.Equal(t, requestID, listed.Actions[0].RequestID)
	assert.Equal(t, requestID, listed.Actions[1].RequestID)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/multi_cell_list.py#L255-L264
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3913-L3916
func TestNovaEmptyMarkersWire(t *testing.T) {
	server := newActionEventServer(t)
	server.act(t, `{"migrate":null}`)

	status, _, body := computeVersionCall(t, server.instance, server.admin, "2.59", http.MethodGet,
		"/os-migrations?marker=", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Migrations []json.RawMessage `json:"migrations"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Len(t, listed.Migrations, 1)

	status, _, body = computeVersionCall(t, server.instance, server.admin, "2.59", http.MethodGet,
		"/servers/"+server.id+"/os-instance-actions?marker=", "")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Marker None could not be found."}}`, string(body))
}
