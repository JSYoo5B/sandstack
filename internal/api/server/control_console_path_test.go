package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The console setter is a SandStack control. Its body is literal log data;
// ADRs 0008 and 0009 require observable effects through the real client path.
// https://www.rfc-editor.org/rfc/rfc3986#section-2.3
// https://www.rfc-editor.org/rfc/rfc3986#section-2.4
func TestEscapedConsoleControlIDPreservesLiteralOutput(t *testing.T) {
	for _, action := range []string{"replace", "restore"} {
		t.Run(action, func(t *testing.T) {
			instance := startServer(t, "")
			provider := authenticate(t, instance)
			clients, ctx := newBootClients(t, instance), t.Context()
			read := func(length int) string {
				t.Helper()
				output, err := servers.ShowConsoleOutput(ctx, clients.compute, fixtureServerID,
					servers.ShowConsoleOutputOpts{Length: length}).Extract()
				require.NoError(t, err)
				return output
			}
			baseline := read(0)
			require.Equal(t, fixtureConsoleOutput, baseline)
			metadata, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
			require.NoError(t, err)
			checkMetadata := func() {
				t.Helper()
				retained, err := servers.Get(ctx, clients.compute, fixtureServerID).Extract()
				require.NoError(t, err)
				assert.Equal(t, metadata, retained)
			}
			encoded := "/_sandstack/compute/servers/" + strings.Replace(fixtureServerID, "-", "%2D", 1) + "/console-output"
			doubled := "/_sandstack/compute/servers/" + strings.Replace(fixtureServerID, "-", "%252D", 1) + "/console-output"
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			const output = "boot%2F+a\nready\nlogin: "
			if action == "restore" {
				status, _, body := request(t, instance, http.MethodPut, consoleControlPath, output, admin)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Equal(t, output, read(0))

				status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)

				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				assert.Equal(t, baseline, read(0))
				status, _, body = request(t, instance, http.MethodPut, encoded, "", admin)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Empty(t, body)
				assert.Empty(t, read(0))
				status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)
				require.Equal(t, http.StatusNoContent, status, "%s", body)
				assert.Equal(t, baseline, read(0))
				checkMetadata()
				return
			}

			status, _, body := request(t, instance, http.MethodPut, encoded, output, admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Empty(t, body)
			assert.Equal(t, output, read(0))
			assert.Equal(t, "ready\nlogin: ", read(2))
			for _, method := range []string{http.MethodPut, http.MethodDelete} {
				for _, invalid := range []string{"missing", "wrong", "duplicate"} {
					if invalid != "duplicate" {
						headers := map[string]string{}
						if invalid == "wrong" {
							headers["X-SandStack-Admin-Token"] = provider.Token()
						}
						status, _, body := request(t, instance, method, encoded, "rejected%2F+log", headers)
						require.Equal(t, http.StatusUnauthorized, status, "%s", body)
					} else {
						req, err := http.NewRequestWithContext(ctx, method, instance.URL+encoded, strings.NewReader("rejected%2F+log"))
						require.NoError(t, err)
						req.Header.Add("X-SandStack-Admin-Token", adminToken)
						req.Header.Add("X-SandStack-Admin-Token", adminToken)
						response, err := instance.Client().Do(req)
						require.NoError(t, err)
						body, readErr := io.ReadAll(response.Body)
						closeErr := response.Body.Close()
						require.NoError(t, readErr)
						require.NoError(t, closeErr)
						require.Equal(t, http.StatusUnauthorized, response.StatusCode, "%s", body)
					}
					assert.Equal(t, output, read(0))
					checkMetadata()
				}
				status, _, body := request(t, instance, method, doubled, "rejected%2F+log", admin)
				require.Equal(t, http.StatusNotFound, status, "%s", body)
				assert.Equal(t, output, read(0))
				checkMetadata()
			}
			status, _, body = request(t, instance, http.MethodDelete, encoded, "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			assert.Equal(t, baseline, read(0))
			checkMetadata()
		})
	}
}
