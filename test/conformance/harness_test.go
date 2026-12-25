package conformance

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	networkID = "6c5a1e4f-0d3b-4f0e-9a76-2b8f1c3d9e10"
	subnetID  = "43d92fea-ce36-4d02-aba4-29806839f902"
	projectID = "b61cd510a075482f8b00e527107a6496"
)

func rawExchange(method, url string, status int, body string) Raw {
	return Raw{
		Method:         method,
		URL:            url,
		RequestHeader:  http.Header{"Content-Type": {"application/json"}},
		Status:         status,
		ResponseHeader: http.Header{"Content-Type": {"application/json"}},
		ResponseBody:   []byte(body),
	}
}

func networkTranscript(t *testing.T, origin, networkStatus string, polls int) Transcript {
	t.Helper()
	normalizer := NewNormalizer()
	normalizer.Endpoint("network", origin+"/networking/")
	normalizer.Alias(projectID, "primary-project")
	normalizer.Scrub("cf1234abcd", "run")
	network := `{"network":{"id":"` + networkID + `","name":"sscf-cf1234abcd-network",` +
		`"project_id":"` + projectID + `","status":"` + networkStatus + `",` +
		`"created_at":"2026-12-04T01:02:03Z","subnets":["` + subnetID + `"],"mtu":1442}}`

	raws := []Raw{rawExchange(http.MethodPost, origin+"/networking/v2.0/networks", http.StatusCreated, network)}
	for poll := 0; poll < polls; poll++ {
		building := rawExchange(http.MethodGet, origin+"/networking/v2.0/networks/"+networkID, http.StatusOK,
			strings.Replace(network, networkStatus, "BUILD", 1))
		building.PollGroup = 1
		raws = append(raws, building)
	}
	final := rawExchange(http.MethodGet, origin+"/networking/v2.0/networks/"+networkID, http.StatusOK, network)
	final.PollGroup = 1
	raws = append(raws, final)
	return normalizer.Transcript("network", "test", raws)
}

func TestNormalizationReplacesVolatileValues(t *testing.T) {
	transcript := networkTranscript(t, "http://192.0.2.10", "ACTIVE", 0)

	require.Len(t, transcript.Exchanges, 2)
	created := transcript.Exchanges[0]
	assert.Equal(t, "network", created.Service)
	assert.Equal(t, "/v2.0/networks", created.Path)
	assert.Equal(t, map[string]any{
		"id":         "{uuid#1}",
		"name":       "sscf-{run}-network",
		"project_id": "{primary-project}",
		"status":     "ACTIVE",
		"created_at": "{time:0000-00-00T00:00:00Z}",
		"subnets":    []any{"{uuid#2}"},
		"mtu":        json.Number("1442"),
	}, created.ResponseBody.(map[string]any)["network"])
	assert.Equal(t, "/v2.0/networks/{uuid#1}", transcript.Exchanges[1].Path)
}

func TestNormalizationKeepsTimestampShapes(t *testing.T) {
	normalizer := NewNormalizer()

	shapes := []string{
		normalizer.text("2026-12-04T01:02:03.123456Z", "updated_at"),
		normalizer.text("2026-12-04T01:02:03.12345Z", "updated_at"),
		normalizer.text("2026-12-04T01:02:03Z", "updated_at"),
		normalizer.text("2026-12-04T01:02:03.000000", "created_at"),
	}

	assert.Equal(t, []string{
		"{time:0000-00-00T00:00:00.fZ}",
		"{time:0000-00-00T00:00:00.fZ}",
		"{time:0000-00-00T00:00:00Z}",
		"{time:0000-00-00T00:00:00.f}",
	}, shapes)
}

func TestNormalizationRedactsCredentialsAndAddresses(t *testing.T) {
	normalizer := NewNormalizer()
	normalizer.Endpoint("identity", "https://cloud.example.test/identity/v3/")
	normalizer.Scrub("cloud.example.test", "auth-host")
	request := rawExchange(http.MethodPost, "https://cloud.example.test/identity/v3/auth/tokens", http.StatusCreated,
		`{"token":{"audit_ids":["Y3lq0p7aTQ2"],"catalog":[{"type":"network","endpoints":[`+
			`{"url":"https://cloud.example.test:9696/networking","interface":"public"}]}],`+
			`"host":"compute-7.internal","mac_address":"fa:16:3e:00:11:22","ip_address":"10.0.0.5"}}`)
	request.RequestBody = []byte(`{"auth":{"identity":{"password":{"user":{"password":"hunter2-secret"}}}}}`)
	request.RequestHeader.Set("X-Auth-Token", "gAAAAA-token")
	request.ResponseHeader.Set("X-Subject-Token", "gAAAAA-issued")
	request.ResponseHeader.Set("X-Openstack-Request-Id", "req-0b9c2d4e-1f3a-4b5c-8d7e-9f0a1b2c3d4e")

	transcript := normalizer.Transcript("identity", "test", []Raw{request})
	encoded, err := json.Marshal(transcript)
	require.NoError(t, err)

	text := string(encoded)
	for _, secret := range []string{"hunter2-secret", "gAAAAA", "cloud.example.test", "compute-7", "Y3lq0p7aTQ2", "fa:16:3e", "10.0.0.5"} {
		assert.NotContains(t, text, secret)
	}
	exchange := transcript.Exchanges[0]
	assert.Equal(t, "{token}", exchange.ResponseHeaders["X-Subject-Token"])
	assert.Equal(t, "req-{uuid}", exchange.ResponseHeaders["X-Openstack-Request-Id"])
	assert.Contains(t, text, `"url":"{origin}/networking"`)
	assert.Contains(t, text, `"password":"{secret}"`)
}

func TestIdenticalTranscriptsHaveNoDifferences(t *testing.T) {
	subject := networkTranscript(t, "http://127.0.0.1:41000", "ACTIVE", 0)
	reference := networkTranscript(t, "http://198.51.100.7", "ACTIVE", 4)

	differences := Compare(subject, reference)

	assert.Empty(t, differences)
}

func TestPerturbedTranscriptReportsDifferences(t *testing.T) {
	subject := networkTranscript(t, "http://127.0.0.1:41000", "ACTIVE", 0)
	reference := networkTranscript(t, "http://198.51.100.7", "ACTIVE", 0)
	body := reference.Exchanges[0].ResponseBody.(map[string]any)["network"].(map[string]any)
	body["mtu"] = "1442"
	body["status"] = "DOWN"
	body["description"] = ""
	delete(body, "subnets")
	reference.Exchanges[1].Status = http.StatusNotFound
	reference.Exchanges[1].ResponseBody = map[string]any{"NeutronError": map[string]any{"message": "Network not found"}}
	reference.Exchanges = append(reference.Exchanges, Exchange{Sequence: 3, Method: http.MethodDelete, Service: "network", Path: "/v2.0/networks/{uuid#1}", Status: http.StatusNoContent})

	differences := Compare(subject, reference)

	kinds := map[Kind][]string{}
	for _, difference := range differences {
		kinds[difference.Kind] = append(kinds[difference.Kind], difference.Field)
	}
	assert.Equal(t, []string{"response.body.network.mtu"}, kinds[KindType])
	assert.Equal(t, []string{"response.body.network.status"}, kinds[KindValue])
	assert.Equal(t, []string{"response.body.network.description", "response.body.NeutronError"}, kinds[KindMissingField])
	assert.Equal(t, []string{"response.body.network.subnets", "response.body.network"}, kinds[KindExtraField])
	assert.Equal(t, []string{"status"}, kinds[KindStatus])
	assert.Len(t, kinds[KindMissingExchange], 1)
	report := Report("network", "subject", "reference", differences)
	assert.Contains(t, report, "response.body.network.mtu [type]: subject number 1442, reference string \"1442\"")
}

func TestCatalogEntriesAreComparedByType(t *testing.T) {
	entry := func(service string) map[string]any {
		return map[string]any{"type": service, "endpoints": []any{}}
	}
	subject := Transcript{Exchanges: []Exchange{{Sequence: 1, Method: "GET", Service: "identity", Path: "/auth/catalog", Status: 200,
		ResponseBody: map[string]any{"catalog": []any{entry("compute"), entry("image")}}}}}
	reference := Transcript{Exchanges: []Exchange{{Sequence: 1, Method: "GET", Service: "identity", Path: "/auth/catalog", Status: 200,
		ResponseBody: map[string]any{"catalog": []any{entry("compute"), entry("compute_legacy"), entry("image")}}}}}

	differences := Compare(subject, reference)

	require.Len(t, differences, 1)
	assert.Equal(t, KindMissingField, differences[0].Kind)
	assert.Equal(t, "response.body.catalog[type=compute_legacy]", differences[0].Field)
}

func TestSecurityGroupRulesAreComparedWithoutTheirOrder(t *testing.T) {
	const (
		ipv4 = `{"id":"%s","created_at":"%s","direction":"egress","ethertype":"IPv4","protocol":null}`
		ipv6 = `{"id":"%s","created_at":"%s","direction":"egress","ethertype":"IPv6","protocol":null}`
		low  = "11111111-1111-4111-8111-111111111111"
		high = "22222222-2222-4222-8222-222222222222"
	)
	transcript := func(rules ...string) Transcript {
		body := `{"security_group":{"id":"33333333-3333-4333-8333-333333333333","security_group_rules":[` +
			strings.Join(rules, ",") + `]}}`
		return NewNormalizer().Transcript("network", "test", []Raw{
			rawExchange(http.MethodPost, "http://192.0.2.10/v2.0/security-groups", http.StatusCreated, body),
		})
	}
	subject := transcript(
		fmt.Sprintf(ipv4, low, "2026-12-04T01:02:04Z"), fmt.Sprintf(ipv6, high, "2026-12-04T01:02:03Z"))
	reference := transcript(
		fmt.Sprintf(ipv6, low, "2026-12-04T01:02:04Z"), fmt.Sprintf(ipv4, high, "2026-12-04T01:02:03Z"))

	assert.Empty(t, Compare(subject, reference))
	assert.NotEmpty(t, Compare(subject, transcript(fmt.Sprintf(ipv4, low, "2026-12-04T01:02:04Z"))))
}

func TestMessageDifferencesAreLabelled(t *testing.T) {
	subject := Transcript{Exchanges: []Exchange{{Sequence: 1, Method: "GET", Service: "volume", Path: "/volumes/{uuid#1}", Status: 404,
		ResponseBody: map[string]any{"itemNotFound": map[string]any{"message": "Volume could not be found."}}}}}
	reference := Transcript{Exchanges: []Exchange{{Sequence: 1, Method: "GET", Service: "volume", Path: "/volumes/{uuid#1}", Status: 404,
		ResponseBody: map[string]any{"itemNotFound": map[string]any{"message": "Volume {uuid#1} could not be found."}}}}}

	differences := Compare(subject, reference)

	require.Len(t, differences, 1)
	assert.Equal(t, KindMessage, differences[0].Kind)
	assert.Equal(t, "response.body.itemNotFound.message", differences[0].Field)
}

func TestAllowListCoversDifferencesWithReason(t *testing.T) {
	allowList, err := ParseAllowList([]byte(`[{"scenario":"network-*","exchange":"GET network /v2.0/networks/*",` +
		`"field":"response.body.network.status","kind":"value","reason":"OVN reports DOWN until a port binds"}]`))
	require.NoError(t, err)
	differences := []Difference{
		{Exchange: "GET network /v2.0/networks/{uuid#1}", Field: "response.body.network.status", Kind: KindValue},
		{Exchange: "GET network /v2.0/networks/{uuid#1}", Field: "response.body.network.mtu", Kind: KindValue},
	}

	applied := allowList.Apply("network-lifecycle", differences)

	assert.Equal(t, "OVN reports DOWN until a port binds", applied[0].Allowed)
	assert.Equal(t, []Difference{differences[1]}, Unallowed(applied))
}

func TestAllowListRejectsEntriesWithoutReason(t *testing.T) {
	_, err := ParseAllowList([]byte(`[{"scenario":"*","exchange":"*","reason":" "}]`))

	assert.ErrorContains(t, err, "no reason")
}

func TestRecorderCapturesOnlyWhileRecording(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(upstream.Close)
	recorder := NewRecorder(nil)
	client := &http.Client{Transport: recorder}
	send := func(payload string) string {
		response, err := client.Post(upstream.URL+"/echo", "application/json", strings.NewReader(payload))
		require.NoError(t, err)
		defer response.Body.Close()
		echoed, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return string(echoed)
	}

	assert.Equal(t, `{"before":1}`, send(`{"before":1}`))
	recorder.Start()
	assert.Equal(t, `{"during":2}`, send(`{"during":2}`))
	resume := recorder.Pause()
	assert.Equal(t, `{"paused":3}`, send(`{"paused":3}`))
	resume()
	recorder.Stop()
	assert.Equal(t, `{"after":4}`, send(`{"after":4}`))

	exchanges := recorder.Exchanges()
	require.Len(t, exchanges, 1)
	assert.Equal(t, `{"during":2}`, string(exchanges[0].RequestBody))
	assert.Equal(t, `{"during":2}`, string(exchanges[0].ResponseBody))
	assert.Equal(t, http.StatusOK, exchanges[0].Status)
}

func TestTargetConfigurationFromEnvironment(t *testing.T) {
	values := map[string]string{
		"SANDSTACK_CONFORMANCE_REFERENCE_CLOUD":     "devstack",
		"SANDSTACK_CONFORMANCE_REFERENCE_ALT_CLOUD": "devstack-alt",
		"SANDSTACK_CONFORMANCE_REFERENCE_SCRUB":     "node-1, node-1.internal",
		"SANDSTACK_CONFORMANCE_SUBJECT_ADMIN_TOKEN": "control",
	}
	lookup := func(name string) string { return values[name] }

	reference, err := LoadTargetConfig(SideReference, lookup)
	require.NoError(t, err)
	_, subjectErr := LoadTargetConfig(SideSubject, lookup)

	assert.False(t, reference.SandStack())
	assert.Equal(t, "devstack-alt", reference.AltCloud)
	assert.Equal(t, []string{"node-1", "node-1.internal"}, reference.Scrub)
	assert.Error(t, subjectErr)
}

func TestNormalizationReplacesZoneSerials(t *testing.T) {
	normalizer := NewNormalizer()

	normalized := normalizer.value(map[string]any{"serial": json.Number("1700000000"), "ttl": json.Number("60")}, "")

	assert.Equal(t, map[string]any{"serial": json.Number("0"), "ttl": json.Number("60")}, normalized)
}
