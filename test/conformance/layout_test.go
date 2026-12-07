package conformance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	subjectOrigin    = "http://127.0.0.1:41000"
	referenceOrigin  = "http://198.51.100.7"
	referenceProject = "0f9e8d7c6b5a49382716a5b4c3d2e1f0"
)

type deployment struct {
	origin       string
	project      string
	projectInURL bool
	network      string
}

func (d deployment) scoped() string {
	if d.projectInURL {
		return "/" + d.project
	}
	return ""
}

func (d deployment) normalizer() *Normalizer {
	normalizer := NewNormalizer()
	normalizer.Alias(d.project, "primary-project")
	normalizer.Catalog([]tokens.CatalogEntry{
		{Type: "compute", Endpoints: []tokens.Endpoint{
			{Interface: "public", Region: "RegionOne", URL: d.origin + "/compute/v2.1" + d.scoped()},
			{Interface: "internal", Region: "RegionOne", URL: "http://internal.example.test/compute/v2.1"},
		}},
		{Type: "block-storage", Endpoints: []tokens.Endpoint{
			{Interface: "public", Region: "RegionOne", URL: d.origin + "/volume/v3" + d.scoped()},
		}},
		{Type: "network", Endpoints: []tokens.Endpoint{
			{Interface: "public", Region: "RegionOne", URL: d.origin + d.network},
		}},
	}, "", "RegionOne")
	return normalizer
}

func (d deployment) links() []string {
	normalizer := d.normalizer()
	return []string{
		normalizer.text(d.origin+"/compute/v2.1"+d.scoped(), "url"),
		normalizer.text(d.origin+"/volume/v3"+d.scoped(), "url"),
		normalizer.text(d.origin+d.network, "url"),
		normalizer.text(d.origin+"/compute"+d.scoped()+"/servers/"+networkID, "href"),
		normalizer.text(d.origin+"/volume"+d.scoped()+"/volumes/"+subnetID, "href"),
		normalizer.text(d.origin+"/compute/v2.1"+d.scoped()+"/servers/"+networkID, "href"),
		normalizer.text(d.origin+d.network+"/v2.0/", "href"),
		normalizer.text(d.origin+"/compute/v2/", "href"),
	}
}

func TestCatalogLayoutsNormalizeToServicePlaceholders(t *testing.T) {
	subject := deployment{origin: subjectOrigin, project: projectID, projectInURL: true, network: "/network"}
	reference := deployment{origin: referenceOrigin, project: referenceProject, network: "/networking"}

	subjectLinks := subject.links()
	referenceLinks := reference.links()

	assert.Equal(t, []string{
		"{compute}/",
		"{volume}/",
		"{network}/",
		"{compute-bookmark}/servers/{uuid#1}",
		"{volume-bookmark}/volumes/{uuid#2}",
		"{compute}/servers/{uuid#1}",
		"{network}/v2.0/",
		"{compute-root}/v2/",
	}, subjectLinks)
	assert.Equal(t, subjectLinks, referenceLinks)
}

func TestLinksOutsideTheTargetLayoutStayDifferent(t *testing.T) {
	subject := deployment{origin: subjectOrigin, project: projectID, projectInURL: true, network: "/network"}.normalizer()
	reference := deployment{origin: referenceOrigin, project: projectID, network: "/networking"}.normalizer()

	unscopedBookmark := subject.text(subjectOrigin+"/compute/servers/"+networkID, "href")
	scopedBookmark := reference.text(referenceOrigin+"/compute/"+projectID+"/servers/"+networkID, "href")
	internalLink := subject.text("http://internal.example.test/compute/v2.1/servers", "href")

	assert.Equal(t, "{origin}/compute/servers/{uuid#1}", unscopedBookmark)
	assert.Equal(t, "{compute-bookmark}/{primary-project}/servers/{uuid#1}", scopedBookmark)
	assert.Equal(t, "{origin}/compute/v2.1/servers", internalLink)
}

func TestProjectScopedCatalogURLsMatchForEveryProject(t *testing.T) {
	const otherProject = "a1b2c3d4e5f60718293a4b5c6d7e8f90"
	subject := deployment{origin: subjectOrigin, project: projectID, projectInURL: true, network: "/network"}.normalizer()
	reference := deployment{origin: referenceOrigin, project: referenceProject, network: "/networking"}.normalizer()

	subjectLinks := []string{
		subject.text(subjectOrigin+"/compute/v2.1/"+otherProject, "url"),
		subject.text(subjectOrigin+"/volume/v3/"+otherProject+"/volumes", "href"),
		subject.text(subjectOrigin+"/compute/"+otherProject+"/servers/"+networkID, "href"),
	}
	referenceLinks := []string{
		reference.text(referenceOrigin+"/compute/v2.1", "url"),
		reference.text(referenceOrigin+"/volume/v3/volumes", "href"),
		reference.text(referenceOrigin+"/compute/servers/"+networkID, "href"),
	}
	legacy := subject.text(subjectOrigin+"/compute/v2/"+otherProject, "url")
	named := subject.text(subjectOrigin+"/compute/v2.1/servers", "href")

	assert.Equal(t, []string{"{compute}/", "{volume}/volumes", "{compute-bookmark}/servers/{uuid#1}"}, subjectLinks)
	assert.Equal(t, subjectLinks, referenceLinks)
	assert.Equal(t, "{compute-root}/v2/{hex32#1}", legacy)
	assert.Equal(t, "{compute-root}/v2.1/servers", named)
}

func TestRoleInferencesAreOrderedByPriorRole(t *testing.T) {
	inference := func(prior, implied string) string {
		return `{"prior_role":{"id":"` + prior + `-id","name":"` + prior + `"},` +
			`"implies":[{"id":"` + implied + `-id","name":"` + implied + `"}]}`
	}
	listing := func(inferences ...string) Transcript {
		return NewNormalizer().Transcript("inferences", "test", []Raw{rawExchange(http.MethodGet,
			"http://192.0.2.10/identity/v3/role_inferences", http.StatusOK,
			`{"role_inferences":[`+strings.Join(inferences, ",")+`]}`)})
	}
	subject := listing(inference("member", "reader"), inference("admin", "member"))
	reference := listing(inference("admin", "member"), inference("member", "reader"))
	changed := listing(inference("admin", "reader"), inference("member", "reader"))

	assert.Empty(t, Compare(subject, reference))
	assert.NotEmpty(t, Compare(subject, changed))
}

func TestProjectListsAreComparedByName(t *testing.T) {
	project := func(name string) map[string]any {
		return map[string]any{"id": "{hex32}", "name": name}
	}
	listing := func(projects ...any) Transcript {
		return Transcript{Exchanges: []Exchange{{
			Sequence: 1, Method: "GET", Service: "identity", Path: "/auth/projects", Status: 200,
			ResponseBody: map[string]any{"projects": projects},
		}}}
	}
	subject := listing(project("{primary-name}"))
	reference := listing(project("invisible_to_admin"), project("{primary-name}"))

	differences := Compare(subject, reference)

	require.Len(t, differences, 1)
	assert.Equal(t, KindMissingField, differences[0].Kind)
	assert.Equal(t, "response.body.projects[name=invisible_to_admin]", differences[0].Field)
}

func TestAllowListCoversOnlyDeploymentFixtures(t *testing.T) {
	allowList, err := LoadAllowList("allowlist.json")
	require.NoError(t, err)
	missing := func(exchange, field string) Difference {
		return Difference{Exchange: exchange, Field: field, Kind: KindMissingField}
	}
	differences := []Difference{
		missing("POST identity /auth/tokens", "response.body.token.catalog[type=placement]"),
		missing("GET identity /auth/catalog", "response.body.catalog[type=compute_legacy]"),
		missing("POST identity /auth/tokens", "response.body.token.roles[name=anotherrole]"),
		missing("GET identity /auth/projects", "response.body.projects[name=invisible_to_admin]"),
		missing("POST identity /auth/tokens", "response.body.token.roles[name=reader]"),
		missing("POST identity /auth/tokens", "response.body.token.catalog[type=compute]"),
	}

	applied := allowList.Apply("identity-token-catalog", differences)

	assert.Equal(t, differences[4:], Unallowed(applied))
}

func TestDefaultVolumeTypeIsAliased(t *testing.T) {
	env := newEnv(t, "volume-type", startInProcess(t, TargetConfig{Side: SideSubject}))

	env.Primary().Volume()

	assert.Equal(t, "{default-volume-type}", env.normalizer.text("standard", "volume_type"))
}

func TestTagListsAreComparedAsSets(t *testing.T) {
	image := func(tags string) Transcript {
		return NewNormalizer().Transcript("image", "test", []Raw{rawExchange(http.MethodGet,
			"http://192.0.2.10/image/v2/images", http.StatusOK, `{"images":[{"tags":`+tags+`}]}`)})
	}
	subject := image(`["sscf-first","sscf-second"]`)
	reference := image(`["sscf-second","sscf-first"]`)
	changed := image(`["sscf-first","sscf-third"]`)

	assert.Empty(t, Compare(subject, reference))
	assert.NotEmpty(t, Compare(subject, changed))
}
