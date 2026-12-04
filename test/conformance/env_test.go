package conformance

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/require"
)

const (
	waitTimeout    = 5 * time.Minute
	cleanupTimeout = 5 * time.Minute
)

type Env struct {
	t           *testing.T
	scenario    string
	target      *target
	recorder    *Recorder
	normalizer  *Normalizer
	run         string
	primary     *Session
	alt         *Session
	admin       *Session
	adminSystem *Session
	volumeType  bool
}

type Session struct {
	env         *Env
	provider    *gophercloud.ProviderClient
	credentials Credentials
	userID      string
	projectID   string
}

func newEnv(t *testing.T, scenario string, target *target) *Env {
	t.Helper()
	env := &Env{
		t:          t,
		scenario:   scenario,
		target:     target,
		recorder:   NewRecorder(transport(target.primary)),
		normalizer: NewNormalizer(),
		run:        "cf" + hex.EncodeToString(randomBytes(4)),
	}
	env.normalizer.Scrub(env.run, "run")
	for _, value := range target.config.Scrub {
		env.normalizer.Scrub(value, "scrubbed")
	}
	if endpoint, err := url.Parse(target.primary.Auth.IdentityEndpoint); err == nil {
		host := endpoint.Hostname()
		if _, err := netip.ParseAddr(host); err != nil && host != "localhost" {
			env.normalizer.Scrub(host, "auth-host")
		}
	}
	env.primary = env.session(target.primary, primaryIdentity)
	return env
}

type identity struct {
	label         string
	alias         string
	administrator bool
}

var (
	primaryIdentity     = identity{label: "primary", alias: "primary"}
	altIdentity         = identity{label: "alt", alias: "alt"}
	adminIdentity       = identity{label: "admin", alias: "admin", administrator: true}
	adminSystemIdentity = identity{label: "admin-system", alias: "admin", administrator: true}
)

type authResult interface {
	ExtractUser() (*tokens.User, error)
	ExtractProject() (*tokens.Project, error)
	ExtractRoles() ([]tokens.Role, error)
	ExtractServiceCatalog() (*tokens.ServiceCatalog, error)
}

func (e *Env) session(credentials Credentials, who identity) *Session {
	e.t.Helper()
	provider, err := openstack.NewClient(credentials.Auth.IdentityEndpoint)
	require.NoError(e.t, err)
	provider.HTTPClient = http.Client{Transport: IdentityTransport{Identity: who.label, Base: e.recorder}}

	resume := e.recorder.Pause()
	err = openstack.Authenticate(e.Ctx(), provider, credentials.Auth)
	resume()
	require.NoError(e.t, err, "authenticate the %s identity", who.label)

	session := &Session{env: e, provider: provider, credentials: credentials}
	if result, ok := provider.GetAuthResult().(authResult); ok {
		user, err := result.ExtractUser()
		require.NoError(e.t, err)
		project, err := result.ExtractProject()
		require.NoError(e.t, err)
		roles, err := result.ExtractRoles()
		require.NoError(e.t, err)
		admin := false
		for _, granted := range roles {
			admin = admin || granted.Name == "admin"
		}
		if who.administrator {
			require.True(e.t, admin, "the %s identity must hold the admin role", who.label)
		} else {
			require.False(e.t, admin, "the %s identity must not hold the admin role", who.label)
		}
		session.userID = user.ID
		e.normalizer.Alias(user.ID, who.alias+"-user")
		if project != nil {
			session.projectID = project.ID
			e.normalizer.Alias(project.ID, who.alias+"-project")
		}
		if !who.administrator {
			e.normalizer.Alias(user.Name, who.alias+"-name")
			if project != nil {
				e.normalizer.Alias(project.Name, who.alias+"-name")
			}
		}
		catalog, err := result.ExtractServiceCatalog()
		require.NoError(e.t, err)
		e.normalizer.Catalog(catalog.Entries, string(credentials.Endpoint.Availability), credentials.Endpoint.Region)
	}
	e.normalizer.Endpoint("identity", provider.IdentityEndpoint)
	return session
}

func (e *Env) Ctx() context.Context {
	return e.t.Context()
}

func (e *Env) Name(suffix string) string {
	return "sscf-" + e.run + "-" + suffix
}

func (e *Env) Primary() *Session {
	return e.primary
}

func (e *Env) Alt() *Session {
	e.t.Helper()
	if e.alt != nil {
		return e.alt
	}
	resume := e.recorder.Pause()
	defer resume()
	credentials, remove, err := e.target.secondIdentity(e.Ctx(), e.run)
	require.NoError(e.t, err, "provision the second identity")
	e.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		if err := remove(ctx); err != nil {
			e.t.Errorf("remove the second identity: %v", err)
		}
	})
	e.alt = e.session(credentials, altIdentity)
	return e.alt
}

func (e *Env) Admin() *Session {
	e.t.Helper()
	if e.admin == nil {
		e.admin = e.administrator(adminProjectScope, adminIdentity)
	}
	return e.admin
}

func (e *Env) AdminSystem() *Session {
	e.t.Helper()
	if e.adminSystem == nil {
		e.adminSystem = e.administrator(adminSystemScope, adminSystemIdentity)
	}
	return e.adminSystem
}

func (e *Env) administrator(scope adminScope, who identity) *Session {
	e.t.Helper()
	var credentials Credentials
	var ok bool
	var err error
	e.Quietly(func() {
		credentials, ok, err = e.target.adminCredentials(e.Ctx(), scope)
	})
	require.NoError(e.t, err, "obtain the %s identity", who.label)
	if !ok {
		variables := "SANDSTACK_CONFORMANCE_" + strings.ToUpper(e.target.config.Side) + "_ADMIN_CLOUD"
		if scope == adminSystemScope {
			variables += " or " + strings.TrimSuffix(variables, "_CLOUD") + "_SYSTEM_CLOUD"
		}
		e.t.Skipf("%s has no %s-scoped administrator; set %s", e.target.config.Label(), scope, variables)
	}
	return e.session(credentials, who)
}

func (e *Env) AdminDomain(suffix string) *domains.Domain {
	e.t.Helper()
	client := e.AdminSystem().Identity()
	var domain *domains.Domain
	var err error
	e.Quietly(func() {
		domain, err = createDomain(e.Ctx(), client, e.Name(suffix))
	})
	require.NoError(e.t, err, "create the %s domain", suffix)
	e.Cleanup("domain "+domain.ID, func(ctx context.Context) error {
		return removeDomain(ctx, client, domain.ID)
	})
	e.Alias(domain.ID, suffix+"-domain")
	return domain
}

func createDomain(ctx context.Context, client *gophercloud.ServiceClient, name string) (*domains.Domain, error) {
	return domains.Create(ctx, client, domains.CreateOpts{Name: name}).Extract()
}

func removeDomain(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	disabled := false
	if _, err := domains.Update(ctx, client, id, domains.UpdateOpts{Enabled: &disabled}).Extract(); err != nil {
		return err
	}
	return domains.Delete(ctx, client, id).ExtractErr()
}

func (e *Env) Alias(value, label string) {
	e.normalizer.Alias(value, label)
}

func (e *Env) Quietly(action func()) {
	resume := e.recorder.Pause()
	defer resume()
	action()
}

func (e *Env) Complete(operation Operation, id string) {
	e.t.Helper()
	require.NoError(e.t, e.target.complete(e.Ctx(), operation, id), "complete %s for %s", operation, id)
}

func (e *Env) Poll(description string, wait func(ctx context.Context) error) {
	e.t.Helper()
	end := e.recorder.Poll()
	defer end()
	ctx, cancel := context.WithTimeout(e.Ctx(), waitTimeout)
	defer cancel()
	require.NoError(e.t, wait(ctx), "wait for %s", description)
}

func (e *Env) PollUntilGone(description string, get func(ctx context.Context) error) {
	e.t.Helper()
	e.Poll(description, func(ctx context.Context) error {
		return waitUntilGone(ctx, get)
	})
}

func waitUntilGone(ctx context.Context, get func(ctx context.Context) error) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		err := get(ctx)
		if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return true, nil
		}
		return false, err
	})
}

func (e *Env) Cleanup(description string, remove func(ctx context.Context) error) {
	e.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		err := remove(ctx)
		if err != nil && !gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			e.t.Errorf("clean up %s: %v", description, err)
		}
	})
}

func (e *Env) transcript() Transcript {
	return e.normalizer.Transcript(e.scenario, e.target.config.Side, e.recorder.Exchanges())
}

func (s *Session) Credentials() Credentials {
	return s.credentials
}

func (s *Session) UserID() string {
	return s.userID
}

func (s *Session) ProjectID() string {
	return s.projectID
}

func (s *Session) Identity() *gophercloud.ServiceClient {
	return s.client("identity", openstack.NewIdentityV3)
}

func (s *Session) Compute() *gophercloud.ServiceClient {
	return s.client("compute", openstack.NewComputeV2)
}

func (s *Session) Image() *gophercloud.ServiceClient {
	return s.client("image", openstack.NewImageV2)
}

func (s *Session) Network() *gophercloud.ServiceClient {
	return s.client("network", openstack.NewNetworkV2)
}

func (s *Session) Volume() *gophercloud.ServiceClient {
	client := s.client("volume", openstack.NewBlockStorageV3)
	s.env.aliasDefaultVolumeType(client)
	return client
}

func (e *Env) aliasDefaultVolumeType(client *gophercloud.ServiceClient) {
	if e.volumeType {
		return
	}
	e.volumeType = true
	var body struct {
		VolumeType struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"volume_type"`
	}
	var err error
	e.Quietly(func() {
		_, err = client.Get(e.Ctx(), client.ServiceURL("types", "default"), &body, nil)
	})
	if err != nil {
		e.t.Logf("default volume type stays unaliased: %v", err)
		return
	}
	e.normalizer.Alias(body.VolumeType.ID, "default-volume-type-id")
	e.normalizer.Alias(body.VolumeType.Name, "default-volume-type")
}

func (s *Session) client(
	service string,
	build func(*gophercloud.ProviderClient, gophercloud.EndpointOpts) (*gophercloud.ServiceClient, error),
) *gophercloud.ServiceClient {
	s.env.t.Helper()
	client, err := build(s.provider, s.credentials.Endpoint)
	require.NoError(s.env.t, err, "find the %s endpoint", service)
	s.env.normalizer.Endpoint(service, client.Endpoint)
	return client
}
