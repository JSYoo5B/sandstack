package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bodylessVariants(t *testing.T, f volumePolicyWireFixture, method, path, version string) map[string][2]string {
	t.Helper()
	answers := map[string][2]string{}
	for name, variant := range map[string]struct{ body, contentType string }{
		"no body":                 {"", ""},
		"empty JSON body":         {"", "application/json"},
		"body without media type": {`{"unread":{}}`, ""},
	} {
		req, err := http.NewRequestWithContext(t.Context(), method,
			f.instance.URL+volumePath+"/"+f.adminProject+path, strings.NewReader(variant.body))
		require.NoError(t, err)
		req.Header.Set("X-Auth-Token", f.admin["X-Auth-Token"])
		req.Header.Set("OpenStack-API-Version", "volume "+version)
		if variant.contentType != "" {
			req.Header.Set("Content-Type", variant.contentType)
		}
		response, err := f.instance.Client().Do(req)
		require.NoError(t, err)
		data, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		answers[name] = [2]string{http.StatusText(response.StatusCode), string(data)}
	}
	return answers
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L722-L734
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L852-L1010
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/__init__.py#L42-L60
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/middleware/fault.py#L43-L81
func TestVolumeRequestsWithoutABodyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	var hosts struct {
		Hosts []struct {
			Name string `json:"host_name"`
		} `json:"hosts"`
	}
	data := f.adminRequest(t, http.MethodGet, "/os-hosts", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &hosts))
	require.NotEmpty(t, hosts.Hosts)

	failed := groupFault(t, http.StatusInternalServerError, "computeFault",
		"The server has either erred or is incapable of performing the requested operation.")
	noAction := groupFault(t, http.StatusBadRequest, "badRequest",
		"There is no such action: None. Verify the request body and Content-Type header and try again.")
	unmapped := groupFault(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.")

	for _, group := range []struct {
		name    string
		version string
		status  int
		want    string
		routes  []string
	}{
		{"schema validated methods", "3.71", http.StatusInternalServerError, failed, []string{
			"POST /volumes", "PUT /volumes/x",
			"POST /volumes/x/metadata", "PUT /volumes/x/metadata", "PUT /volumes/x/metadata/k",
			"POST /snapshots", "PUT /snapshots/x",
			"POST /snapshots/x/metadata", "PUT /snapshots/x/metadata", "PUT /snapshots/x/metadata/k",
			"POST /backups", "PUT /backups/x", "POST /backups/x/restore", "POST /backups/import_record",
			"POST /attachments", "PUT /attachments/x",
			"POST /os-volume-transfer", "POST /os-volume-transfer/x/accept",
			"POST /volume-transfers", "POST /volume-transfers/x/accept",
			"POST /groups", "PUT /groups/x", "DELETE /groups/x", "POST /group_snapshots",
			"POST /consistencygroups", "POST /consistencygroups/create_from_src",
			"PUT /consistencygroups/x", "PUT /consistencygroups/x/update",
			"DELETE /consistencygroups/x", "POST /consistencygroups/x/delete", "POST /cgsnapshots",
			"POST /group_types", "PUT /group_types/x",
			"POST /group_types/x/group_specs", "PUT /group_types/x/group_specs/k",
			"POST /types", "PUT /types/x", "POST /types/x/extra_specs", "PUT /types/x/extra_specs/k",
			"POST /types/x/encryption", "PUT /types/x/encryption/k",
			"POST /qos-specs", "PUT /qos-specs/x", "PUT /qos-specs/x/delete_keys",
			"PUT /os-quota-sets/x", "PUT /os-quota-class-sets/x", "PUT /default-types/x",
			"PUT /os-hosts/" + hosts.Hosts[0].Name,
			"PUT /os-services/enable", "PUT /os-services/disable", "PUT /os-services/disable-log-reason",
			"PUT /os-services/freeze", "PUT /os-services/thaw", "PUT /os-services/failover_host",
			"PUT /os-services/set-log", "PUT /os-services/get-log",
			"PUT /clusters/enable", "PUT /clusters/disable", "POST /workers/cleanup",
			"POST /os-volume-manage", "POST /manageable_volumes",
			"POST /os-snapshot-manage", "POST /manageable_snapshots",
		}},
		{"actions named by the body", "3.71", http.StatusBadRequest, noAction, []string{
			"POST /volumes/x/action", "POST /snapshots/x/action", "POST /backups/x/action",
			"POST /attachments/x/action", "POST /types/x/action", "POST /groups/x/action", "POST /groups/action",
			"POST /group_snapshots/x/action",
		}},
		{"methods before their version", "3.6", http.StatusNotFound, unmapped, []string{
			"PUT /backups/x", "POST /attachments", "PUT /attachments/x", "POST /groups", "PUT /groups/x",
			"POST /group_snapshots", "POST /group_types", "PUT /group_types/x", "PUT /default-types/x",
			"PUT /clusters/enable", "POST /workers/cleanup", "PUT /os-services/set-log",
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			for _, route := range group.routes {
				method, path, _ := strings.Cut(route, " ")

				for variant, answer := range bodylessVariants(t, f, method, path, group.version) {
					assert.Equal(t, http.StatusText(group.status), answer[0], "%s: %s", route, variant)
					assert.JSONEq(t, group.want, answer[1], "%s: %s", route, variant)
				}
			}
		})
	}
}
