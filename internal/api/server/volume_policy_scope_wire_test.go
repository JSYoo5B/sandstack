package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const projectScopeRefusal = `{"forbidden":{"code":403,"message":"A project-scoped token is required."}}`

func grantedScopeToken(t *testing.T, instance *httptest.Server, name, grantPath, roleID, scope string) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, name, "default")
	status, data := keystoneRequest(t, instance, admin, http.MethodPut, grantPath+"/users/"+user+"/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, instance, user, scope)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	return token
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L897-L901
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/context.py#L208-L255
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L213-L230
func TestVolumeTokensWithoutProjectFollowCinderChecksWire(t *testing.T) {
	instance := startServer(t, "")
	projectID := volumeProjectID(t, authenticate(t, instance))
	tokens := map[string]string{
		"system admin": issueAdminToken(t, instance, `{"scope":"system"}`).ID,
		"domain admin": grantedScopeToken(t, instance, "volume-domain-admin", "/domains/default", adminRoleID,
			`{"domain":{"id":"default"}}`),
		"system reader": grantedScopeToken(t, instance, "volume-system-reader", "/system", readerRoleID,
			`{"system":{"all":true}}`),
		"domain reader": grantedScopeToken(t, instance, "volume-domain-reader", "/domains/default", readerRoleID,
			`{"domain":{"id":"default"}}`),
	}
	volume := "/volumes/" + fixtureVolumeID
	missing := "/volumes/00000000-0000-0000-0000-000000000000"

	for _, test := range []struct {
		name, method, path, body string
		admin, reader            int
		adminBody                string
	}{
		{"own list", http.MethodGet, "/volumes", "", 200, 403, `{"volumes":[]}`},
		{"list across projects", http.MethodGet, "/volumes/detail?all_tenants=1", "", 200, 403, ""},
		{"own groups", http.MethodGet, "/groups", "", 200, 403, `{"groups":[]}`},
		{"show", http.MethodGet, volume, "", 200, 403, ""},
		{"missing volume", http.MethodGet, missing, "", 404, 403, ""},
		{"update", http.MethodPut, volume, `{"volume":{"description":"scoped"}}`, 200, 403, ""},
		{"admin rule", http.MethodGet, "/os-services", "", 200, 403, ""},
		{"create", http.MethodPost, "/volumes", `{"volume":{"size":1}}`, 403, 403, projectScopeRefusal},
		{"no rule", http.MethodGet, "/os-availability-zone", "", 200, 200, ""},
		{"no rule filters", http.MethodGet, "/resource_filters", "", 200, 200, ""},
		{"project in the URL", http.MethodGet, "/" + projectID + volume, "", 400, 400, ""},
	} {
		for scope, token := range tokens {
			t.Run(test.name+" "+scope, func(t *testing.T) {
				want, wantBody := test.admin, test.adminBody
				if scope == "system reader" || scope == "domain reader" {
					want, wantBody = test.reader, ""
				}
				status, _, body := request(t, instance, test.method, volumePath+test.path, test.body, map[string]string{
					"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.40",
				})

				require.Equal(t, want, status, "%s", body)
				switch {
				case wantBody != "":
					assert.JSONEq(t, wantBody, string(body))
				case want == http.StatusForbidden:
					assert.JSONEq(t, projectScopeRefusal, string(body))
				case test.name == "list across projects" || test.name == "show":
					assert.Contains(t, string(body), fixtureVolumeID)
				}
			})
		}
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/used_limits.py#L27-L58
func TestVolumeLimitsOmitUsageWithoutReaderWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	service := map[string]string{"X-Auth-Token": imagePolicyToken(t, f.instance, f.project, "service")}
	absolute := func(auth map[string]string) map[string]int {
		t.Helper()
		body := f.send(t, http.MethodGet, volumePath+"/limits", "", auth, http.StatusOK)
		var decoded struct {
			Limits struct {
				Absolute map[string]int `json:"absolute"`
			} `json:"limits"`
		}
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded.Limits.Absolute
	}
	owner := absolute(f.owner)
	require.Len(t, owner, 10)

	assert.Equal(t, map[string]int{
		"maxTotalVolumes": owner["maxTotalVolumes"], "maxTotalSnapshots": owner["maxTotalSnapshots"],
		"maxTotalVolumeGigabytes": owner["maxTotalVolumeGigabytes"], "maxTotalBackups": owner["maxTotalBackups"],
		"maxTotalBackupGigabytes": owner["maxTotalBackupGigabytes"],
	}, absolute(service))
}
