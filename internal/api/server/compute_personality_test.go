package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L479-L528
func TestNovaPersonalityWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	create := func(personality string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, "2.56", http.MethodPost, "/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+
				`","flavorRef":"1","networks":"none","personality":`+personality+`}}`)
	}
	file := func(path string, size int) string {
		return `{"path":"` + path + `","contents":"` + strings.Repeat("A", size) + `"}`
	}

	for _, test := range []struct {
		personality string
		status      int
		code        string
		message     string
	}{
		{`null`, 400, "badRequest",
			"Invalid input for field/attribute personality. Value: None. None is not of type 'array'"},
		{`[{"path":"/a","contents":"a"}]`, 400, "badRequest",
			"Invalid input for field/attribute contents. Value: a. 'a' is not a 'base64'"},
		{`[{"path":"/a","contents":"","mode":1}]`, 400, "badRequest",
			"Invalid input for field/attribute 0. Value: {'path': '/a', 'contents': '', 'mode': 1}. " +
				"Additional properties are not allowed ('mode' was unexpected)"},
		{`[{"path":"/a"}]`, 500, "computeFault",
			"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
				"and attach the Nova API log if possible.\n<class 'KeyError'>"},
		{`[` + strings.Repeat(file("/a", 4)+",", 5) + file("/a", 4) + `]`,
			403, "forbidden", "Personality file limit exceeded"},
		{`[` + file("/"+strings.Repeat("a", 255), 4) + `]`,
			403, "forbidden", "Personality file path exceeds maximum 255"},
		{`[` + file("/a", 10244) + `]`, 403, "forbidden", "Personality file content exceeds maximum 10240"},
	} {
		status, headers, body := create(test.personality)

		requireNovaMessage(t, test.status, test.code, test.message, status, headers, body)
	}

	status, _, body := create(`[` + file("/etc/motd", 4) + `]`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
}

func TestGophercloudBootsAndRebuildsNovaServerWithPersonality(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	files := servers.Personality{&servers.File{Path: "/etc/motd", Contents: []byte("hello")}}

	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", Personality: files,
	}, nil).Extract()
	require.NoError(t, err)

	_, err = servers.Rebuild(t.Context(), clients.compute, created.ID, servers.RebuildOpts{
		ImageRef: fixtureImageID, Personality: files,
	}).Extract()
	require.NoError(t, err)
}
