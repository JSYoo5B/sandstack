package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L738-L819
func TestComputeEmptyQuerySchemasFailOnParametersWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	// A member fails the policy of the administrator routes, so the fault
	// also shows that Nova reads the query first.
	for _, tc := range []struct{ version, path string }{
		{"2.42", "/os-hosts/sandstack"},
		{"2.1", "/os-hosts/sandstack/startup"},
		{"2.1", "/os-hosts/sandstack/shutdown"},
		{"2.1", "/os-hosts/sandstack/reboot"},
		{"2.87", "/os-hypervisors/statistics"},
		{"2.87", "/os-hypervisors/1/uptime"},
		{"2.52", "/os-hypervisors/sandstack/search"},
		{"2.52", "/os-hypervisors/sandstack/servers"},
		{"2.35", "/os-networks"},
		{"2.35", "/os-networks/missing"},
		{"2.35", "/os-tenant-networks"},
		{"2.35", "/os-tenant-networks/missing"},
		{"2.35", "/os-floating-ips"},
		{"2.35", "/os-floating-ips/missing"},
		{"2.35", "/os-baremetal-nodes"},
		{"2.35", "/os-baremetal-nodes/missing"},
		{"2.38", "/images/missing/metadata"},
		{"2.38", "/images/missing/metadata/key"},
		{"2.1", "/os-cells"},
		{"2.100", "/os-agents"},
	} {
		for _, query := range []string{"?any=1", "?any"} {
			status, _, body := computeVersionCall(t, instance, member, tc.version, http.MethodGet, tc.path+query, "")

			require.Equal(t, http.StatusInternalServerError, status, "%s%s: %s", tc.path, query, body)
			assert.Contains(t, string(body), `"computeFault"`, tc.path)
			assert.Contains(t, string(body), "KeyError", tc.path)
		}
	}
}

func TestComputeEmptyQuerySchemasApplyOnlyWhileServedWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, tc := range []struct {
		version, method, path string
		status                int
	}{
		{"2.43", http.MethodGet, "/os-hosts/sandstack?any=1", http.StatusNotFound},
		{"2.88", http.MethodGet, "/os-hypervisors/statistics?any=1", http.StatusNotFound},
		{"2.53", http.MethodGet, "/os-hypervisors/sandstack/search?any=1", http.StatusNotFound},
		{"2.36", http.MethodGet, "/os-networks?any=1", http.StatusNotFound},
		{"2.36", http.MethodGet, "/os-baremetal-nodes?any=1", http.StatusNotFound},
		{"2.39", http.MethodGet, "/images/missing/metadata?any=1", http.StatusNotFound},
		{"2.1", http.MethodGet, "/os-floating-ip-pools?any=1", http.StatusOK},
		{"2.1", http.MethodGet, "/os-hosts?any=1", http.StatusOK},
		{"2.1", http.MethodGet, "/os-hypervisors/statistics?", http.StatusOK},
		{"2.1", http.MethodDelete, "/os-agents/1?any=1", http.StatusGone},
	} {
		status, _, body := computeVersionCall(t, instance, admin, tc.version, tc.method, tc.path, "")

		assert.Equal(t, tc.status, status, "%s %s: %s", tc.version, tc.path, body)
	}
}
