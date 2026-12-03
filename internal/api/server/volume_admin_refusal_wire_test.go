package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

const (
	resourceNotFound   = "The resource could not be found."
	unknownVolumeID    = "0f9a2c3e-4b5d-4e6f-8a7b-9c0d1e2f3a4b"
	cinderBooleanValue = "[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', " +
		"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"
	serverErrorMessage = "The server has either erred or is incapable of performing\r\n" +
		"the requested operation.\r\n"
)

type adminRefusalCase struct {
	name        string
	method      string
	path        string
	version     string
	body        string
	contentType string
	status      int
	kind        string
	message     string
}

func policyRefusal(rule string) string {
	return "Policy doesn't allow " + rule + " to be performed."
}

func runAdminRefusalCases(t *testing.T, cases []adminRefusalCase) {
	t.Helper()
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	base := volumePath + "/" + volumeProjectID(t, provider)

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token":          provider.Token(),
				"OpenStack-API-Version": "volume " + test.version,
			}
			if test.contentType != "" {
				headers["Content-Type"] = test.contentType
			}

			status, responseHeaders, data := request(t, instance, test.method, base+test.path, test.body, headers)

			require.Equal(t, test.status, status, "%s", data)
			requireJSON(t, responseHeaders)
			assert.Equal(t, "volume "+test.version, responseHeaders.Get("OpenStack-API-Version"))
			assert.Equal(t, "OpenStack-API-Version", responseHeaders.Get("Vary"))
			var fault map[string]struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(data, &fault))
			require.Contains(t, fault, test.kind, "%s", data)
			assert.Len(t, fault, 1)
			assert.Equal(t, test.status, fault[test.kind].Code)
			assert.Equal(t, test.message, fault[test.kind].Message)
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/clusters.py#L35-L162
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L184-L194
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/clusters.py#L25-L47
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L139-L147
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L214-L220
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L836-L895
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1001-L1010
func TestClusterAdminRefusalWire(t *testing.T) {
	updateRule := policyRefusal("clusters:update")
	runAdminRefusalCases(t, []adminRefusalCase{
		{
			name: "list below 3.7", method: http.MethodGet, path: "/clusters", version: "3.6",
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "list at 3.7", method: http.MethodGet, path: "/clusters", version: "3.7",
			status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("clusters:get_all"),
		},
		{
			name: "list with invalid filter", method: http.MethodGet, path: "/clusters?is_up=maybe&bogus=1",
			version: "3.44", status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("clusters:get_all"),
		},
		{
			name: "detail below 3.7", method: http.MethodGet, path: "/clusters/detail", version: "3.0",
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "detail at 3.7", method: http.MethodGet, path: "/clusters/detail", version: "3.7",
			status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("clusters:get_all"),
		},
		{
			name: "show below 3.7", method: http.MethodGet, path: "/clusters/cluster1", version: "3.6",
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "show unknown cluster at 3.7", method: http.MethodGet, path: "/clusters/cluster1?binary=x",
			version: "3.7", status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("clusters:get"),
		},
		{
			name: "enable below 3.7 with valid body", method: http.MethodPut, path: "/clusters/enable", version: "3.6",
			body: `{"name":"cluster1"}`, status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "enable below 3.7 with invalid body", method: http.MethodPut, path: "/clusters/enable", version: "3.6",
			body: `{}`, status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "enable below 3.7 with malformed body", method: http.MethodPut, path: "/clusters/enable",
			version: "3.6", body: `{"name":`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Malformed request body",
		},
		{
			name: "enable with unsupported content type", method: http.MethodPut, path: "/clusters/enable",
			version: "3.6", body: `{"name":"cluster1"}`, contentType: "text/plain",
			status: http.StatusUnsupportedMediaType, kind: "badMediaType", message: "Unsupported Content-Type",
		},
		{
			name: "enable at 3.7", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			body: `{"name":"cluster1","binary":null}`, status: http.StatusForbidden, kind: "forbidden",
			message: updateRule,
		},
		{
			name: "enable without body", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			status: http.StatusInternalServerError, kind: "computeFault", message: serverErrorMessage,
		},
		{
			name: "enable without name", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			body: `{"binary":"cinder-volume"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "'name' is a required property",
		},
		{
			name: "enable with empty name", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			body: `{"name":""}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute name. Value: . '' should be non-empty",
		},
		{
			name: "enable with blank name", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			body: `{"name":"   "}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "An invalid 'name' value was provided. The 'name' can not be empty.",
		},
		{
			name: "enable with disabled reason", method: http.MethodPut, path: "/clusters/enable", version: "3.7",
			body: `{"name":"cluster1","disabled_reason":"x"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Additional properties are not allowed ('disabled_reason' was unexpected)",
		},
		{
			name: "disable at 3.7", method: http.MethodPut, path: "/clusters/disable", version: "3.7",
			body: `{"name":"cluster1","disabled_reason":" maintenance "}`, status: http.StatusForbidden,
			kind: "forbidden", message: updateRule,
		},
		{
			name: "disable below 3.7", method: http.MethodPut, path: "/clusters/disable", version: "3.6",
			body: `{"name":"cluster1"}`, status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "disable with numeric binary", method: http.MethodPut, path: "/clusters/disable", version: "3.7",
			body: `{"name":"cluster1","binary":5}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute binary. Value: 5. 5 is not of type 'string', 'null'",
		},
		{
			name: "disable with blank reason", method: http.MethodPut, path: "/clusters/disable", version: "3.7",
			body: `{"name":"cluster1","disabled_reason":"   "}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute disabled_reason. Value:    . '   ' is not a 'disabled_reason'",
		},
		{
			name: "disable with array body", method: http.MethodPut, path: "/clusters/disable", version: "3.7",
			body: `[]`, status: http.StatusBadRequest, kind: "badRequest",
			message: "[] is not of type 'object'",
		},
	})
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/resource_common_manage.py#L39-L85
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_manage.py#L32-L39
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshot_manage.py#L32-L36
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_manage.py#L49-L109
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/snapshot_manage.py#L41-L93
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_manage.py#L24-L51
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshot_manage.py#L23-L42
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/__init__.py#L27-L66
func TestManageableResourceAdminRefusalWire(t *testing.T) {
	validVolume := `{"volume":{"host":"host@lvm#pool","ref":{"source-name":"lv"},"name":"managed",` +
		`"bootable":"yes","metadata":{"key":"value"}}}`
	validSnapshot := `{"snapshot":{"volume_id":"` + fixtureVolumeID + `","ref":{"source-name":"snap"}}}`
	runAdminRefusalCases(t, []adminRefusalCase{
		{
			name: "list volumes below 3.8", method: http.MethodGet, path: "/manageable_volumes", version: "3.7",
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "list volumes at 3.8", method: http.MethodGet, path: "/manageable_volumes?sort=bogus", version: "3.8",
			status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("volume_extension:list_manageable"),
		},
		{
			name: "detail volumes below 3.8", method: http.MethodGet, path: "/manageable_volumes/detail",
			version: "3.7", status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "detail volumes at 3.8", method: http.MethodGet, path: "/manageable_volumes/detail", version: "3.8",
			status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("volume_extension:list_manageable"),
		},
		{
			name: "list snapshots below 3.8", method: http.MethodGet, path: "/manageable_snapshots", version: "3.7",
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "list snapshots at 3.8", method: http.MethodGet, path: "/manageable_snapshots", version: "3.8",
			status: http.StatusForbidden, kind: "forbidden", message: policyRefusal("snapshot_extension:list_manageable"),
		},
		{
			name: "detail snapshots below 3.8", method: http.MethodGet, path: "/manageable_snapshots/detail",
			version: "3.0", status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "detail snapshots at 3.8", method: http.MethodGet, path: "/manageable_snapshots/detail",
			version: "3.44", status: http.StatusForbidden, kind: "forbidden",
			message: policyRefusal("snapshot_extension:list_manageable"),
		},
		{
			name: "manage volume below 3.8 with valid body", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.0", body: validVolume, status: http.StatusNotFound, kind: "itemNotFound",
			message: resourceNotFound,
		},
		{
			name: "manage volume below 3.8 without ref", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.0", body: `{"volume":{"host":"host1"}}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute volume. Value: {'host': 'host1'}. 'ref' is a required property",
		},
		{
			name: "manage volume below 3.8 without body", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.7", status: http.StatusInternalServerError, kind: "computeFault", message: serverErrorMessage,
		},
		{
			name: "manage volume at 3.8", method: http.MethodPost, path: "/manageable_volumes", version: "3.8",
			body: validVolume, status: http.StatusForbidden, kind: "forbidden",
			message: policyRefusal("volume_extension:volume_manage"),
		},
		{
			name: "manage volume with cluster before 3.16", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.15", body: `{"volume":{"ref":"lv","cluster":"cluster1"}}`, status: http.StatusBadRequest,
			kind: "badRequest",
			message: "Invalid input for field/attribute volume. Value: {'ref': 'lv', 'cluster': 'cluster1'}. " +
				"Additional properties are not allowed ('cluster' was unexpected)",
		},
		{
			name: "manage volume with cluster at 3.16", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.16", body: `{"volume":{"ref":"lv","cluster":"cluster1"}}`, status: http.StatusForbidden,
			kind: "forbidden", message: policyRefusal("volume_extension:volume_manage"),
		},
		{
			name: "manage volume with invalid host", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":"lv","host":"bad host"}}`, status: http.StatusBadRequest,
			kind: "badRequest",
			message: `Invalid input for field/attribute host. Value: bad host. 'bad host' does not match ` +
				`'^[a-zA-Z0-9-._#@:/+\\[\\]]*$'`,
		},
		{
			name: "manage volume with invalid bootable", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":"lv","bootable":"maybe"}}`, status: http.StatusBadRequest,
			kind: "badRequest",
			message: "Invalid input for field/attribute bootable. Value: maybe. 'maybe' is not one of " +
				cinderBooleanValue,
		},
		{
			name: "manage volume with invalid ref", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":5}}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute ref. Value: 5. 5 is not of type 'object', 'string'",
		},
		{
			name: "manage volume with invalid metadata key", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":"lv","metadata":{"bad*key":"v","ok":"v"}}}`,
			status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute metadata. Value: {'bad*key': 'v', 'ok': 'v'}. " +
				"'bad*key' does not match any of the regexes: '^[a-zA-Z0-9-_:. /]{1,255}$'",
		},
		{
			name: "manage volume with numeric metadata value", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":"lv","metadata":{"key":1}}}`,
			status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute key. Value: 1. 1 is not of type 'string'",
		},
		{
			name: "manage volume with extra top-level field", method: http.MethodPost, path: "/manageable_volumes",
			version: "3.8", body: `{"volume":{"ref":"lv"},"extra":1,"another":2}`,
			status: http.StatusBadRequest, kind: "badRequest",
			message: "Additional properties are not allowed ('another', 'extra' were unexpected)",
		},
		{
			name: "manage snapshot below 3.8 with valid body", method: http.MethodPost, path: "/manageable_snapshots",
			version: "3.7", body: validSnapshot, status: http.StatusNotFound, kind: "itemNotFound",
			message: resourceNotFound,
		},
		{
			name: "manage snapshot below 3.8 without volume", method: http.MethodPost, path: "/manageable_snapshots",
			version: "3.0", body: `{"snapshot":{"ref":"snap"}}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute snapshot. Value: {'ref': 'snap'}. " +
				"'volume_id' is a required property",
		},
		{
			name: "manage snapshot below 3.8 with invalid volume", method: http.MethodPost,
			path: "/manageable_snapshots", version: "3.0", body: `{"snapshot":{"ref":"snap","volume_id":"vol"}}`,
			status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute volume_id. Value: vol. 'vol' is not a 'uuid'",
		},
		{
			name: "manage snapshot of unknown volume", method: http.MethodPost, path: "/manageable_snapshots",
			version: "3.8", body: `{"snapshot":{"ref":null,"volume_id":"` + unknownVolumeID + `"}}`,
			status: http.StatusNotFound, kind: "itemNotFound",
			message: "Volume " + unknownVolumeID + " could not be found.",
		},
		{
			name: "manage snapshot at 3.8", method: http.MethodPost, path: "/manageable_snapshots", version: "3.8",
			body: validSnapshot, status: http.StatusForbidden, kind: "forbidden",
			message: policyRefusal("snapshot_extension:snapshot_manage"),
		},
	})
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/workers.py#L40-L47
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L314-L317
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/workers.py#L23-L36
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L137-L285
func TestWorkerCleanupAdminRefusalWire(t *testing.T) {
	refusal := policyRefusal("workers:cleanup")
	runAdminRefusalCases(t, []adminRefusalCase{
		{
			name: "below 3.24", method: http.MethodPost, path: "/workers/cleanup", version: "3.23", body: `{}`,
			status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "empty object at 3.24", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{}`, status: http.StatusForbidden, kind: "forbidden", message: refusal,
		},
		{
			name: "full filter", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"cluster_name":"cluster@backend","disabled":"false","host":"host1","is_up":true,` +
				`"binary":"cinder-volume","resource_id":"` + fixtureVolumeID + `","resource_type":"Volume",` +
				`"service_id":"12"}`,
			status: http.StatusForbidden, kind: "forbidden", message: refusal,
		},
		{
			name: "without body", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			status: http.StatusInternalServerError, kind: "computeFault", message: serverErrorMessage,
		},
		{
			name: "null body", method: http.MethodPost, path: "/workers/cleanup", version: "3.24", body: `null`,
			status: http.StatusBadRequest, kind: "badRequest", message: "None is not of type 'object'",
		},
		{
			name: "backup binary", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"binary":"cinder-backup"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute binary. Value: cinder-backup. " +
				"'cinder-backup' is not one of ['cinder-volume', 'cinder-scheduler']",
		},
		{
			name: "invalid resource ID", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"resource_id":"abc"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute resource_id. Value: abc. " +
				"'abc' is not valid under any of the given schemas",
		},
		{
			name: "non-numeric service ID", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"service_id":"12a"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute service_id. Value: 12a. '12a' does not match '^[0-9]*$'",
		},
		{
			name: "fractional service ID", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"service_id":1.5}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute service_id. Value: 1.5. " +
				"1.5 is not of type 'integer', 'string', 'null'",
		},
		{
			name: "empty host", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"host":""}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute host. Value: . '' should be non-empty",
		},
		{
			name: "invalid boolean", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"is_up":"maybe"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute is_up. Value: maybe. 'maybe' is not one of " +
				cinderBooleanValue,
		},
		{
			name: "property order", method: http.MethodPost, path: "/workers/cleanup", version: "3.24",
			body: `{"service_id":"x","cluster_name":"bad name"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute cluster_name. Value: bad name. " +
				"'bad name' does not match '^[a-zA-Z0-9-._#@:/+]*$'",
		},
	})
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/services.py#L188-L240
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L372-L375
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/services.py#L43-L63
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L314-L317
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L786-L795
func TestServiceLogLevelAdminRefusalWire(t *testing.T) {
	refusal := policyRefusal("volume_extension:services:update")
	runAdminRefusalCases(t, []adminRefusalCase{
		{
			name: "set below 3.32", method: http.MethodPut, path: "/os-services/set-log", version: "3.31",
			body: `{"level":"debug"}`, status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "set at 3.32", method: http.MethodPut, path: "/os-services/set-log", version: "3.32",
			body:   `{"binary":"*","server":null,"prefix":"cinder","level":"debug"}`,
			status: http.StatusForbidden, kind: "forbidden", message: refusal,
		},
		{
			name: "set unknown level", method: http.MethodPut, path: "/os-services/set-log", version: "3.32",
			body: `{"level":"verbose"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input received: verbose is not a valid log level.",
		},
		{
			name: "set null level", method: http.MethodPut, path: "/os-services/set-log", version: "3.32",
			body: `{"level":null}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input received:  is not a valid log level.",
		},
		{
			name: "set unknown binary", method: http.MethodPut, path: "/os-services/set-log", version: "3.32",
			body: `{"binary":"nova-compute"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Invalid input for field/attribute binary. Value: nova-compute. 'nova-compute' is not one of " +
				"['cinder-scheduler', 'cinder-volume', 'cinder-backup', 'cinder-api', '', '*']",
		},
		{
			name: "get below 3.32", method: http.MethodPut, path: "/os-services/get-log", version: "3.0",
			body: `{}`, status: http.StatusNotFound, kind: "itemNotFound", message: resourceNotFound,
		},
		{
			name: "get at 3.32", method: http.MethodPut, path: "/os-services/get-log", version: "3.32",
			body: `{"binary":"cinder-volume"}`, status: http.StatusForbidden, kind: "forbidden", message: refusal,
		},
		{
			name: "get with level", method: http.MethodPut, path: "/os-services/get-log", version: "3.32",
			body: `{"level":"debug"}`, status: http.StatusBadRequest, kind: "badRequest",
			message: "Additional properties are not allowed ('level' was unexpected)",
		},
		{
			name: "get with long prefix", method: http.MethodPut, path: "/os-services/get-log", version: "3.32",
			body: `{"prefix":` + string(mustJSON(t, strings.Repeat("p", 256))) + `}`, status: http.StatusBadRequest,
			kind: "badRequest",
			message: "Invalid input for field/attribute prefix. Value: " + strings.Repeat("p", 256) + ". '" + strings.Repeat("p", 256) +
				"' is too long",
		},
	})
}
