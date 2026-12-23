package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py
func TestComputeChangeFiltersIncludeTheReportedSecondWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID
	read := func(path string, into any) {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, admin, "2.66", http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		require.NoError(t, json.Unmarshal(body, into))
	}
	status, _, body := computeVersionCall(t, instance, admin, "2.66", http.MethodPost, server+"/action",
		`{"migrate":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var shown struct {
		Server struct {
			Updated string `json:"updated"`
		} `json:"server"`
	}
	read(server, &shown)
	type updated struct {
		UpdatedAt string `json:"updated_at"`
	}
	var actions struct {
		InstanceActions []updated `json:"instanceActions"`
	}
	read(server+"/os-instance-actions", &actions)
	require.NotEmpty(t, actions.InstanceActions)
	var migrations struct {
		Migrations []updated `json:"migrations"`
	}
	read("/os-migrations", &migrations)
	require.NotEmpty(t, migrations.Migrations)
	for _, filter := range []string{"changes-since", "changes-before"} {
		var servers struct {
			Servers []json.RawMessage `json:"servers"`
		}
		var filtered struct {
			InstanceActions []updated `json:"instanceActions"`
		}
		var moved struct {
			Migrations []updated `json:"migrations"`
		}
		at := func(moment string) string { return "?" + filter + "=" + url.QueryEscape(moment) }

		read("/servers/detail"+at(shown.Server.Updated), &servers)
		read(server+"/os-instance-actions"+at(actions.InstanceActions[0].UpdatedAt[:19]+"Z"), &filtered)
		read("/os-migrations"+at(migrations.Migrations[0].UpdatedAt[:19]+"Z"), &moved)

		assert.NotEmpty(t, servers.Servers, filter)
		assert.NotEmpty(t, filtered.InstanceActions, filter)
		assert.NotEmpty(t, moved.Migrations, filter)
	}
}
