package conformance

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/require"
)

const (
	waitTimeout    = 5 * time.Minute
	cleanupTimeout = 5 * time.Minute
)

type Env struct {
	t          *testing.T
	scenario   string
	target     *target
	recorder   *Recorder
	normalizer *Normalizer
	run        string
	primary    *Session
	alt        *Session
	volumeType bool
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
	env.primary = env.session(target.primary, "primary")
	return env
}

func (e *Env) session(credentials Credentials, role string) *Session {
	e.t.Helper()
	provider, err := openstack.NewClient(credentials.Auth.IdentityEndpoint)
	require.NoError(e.t, err)
	provider.HTTPClient = http.Client{Transport: e.recorder}

	resume := e.recorder.Pause()
	err = openstack.Authenticate(e.Ctx(), provider, credentials.Auth)
	resume()
	require.NoError(e.t, err, "authenticate the %s identity", role)

	session := &Session{env: e, provider: provider, credentials: credentials}
	if result, ok := provider.GetAuthResult().(tokens.CreateResult); ok {
		user, err := result.ExtractUser()
		require.NoError(e.t, err)
		project, err := result.ExtractProject()
		require.NoError(e.t, err)
		roles, err := result.ExtractRoles()
		require.NoError(e.t, err)
		for _, granted := range roles {
			require.NotEqual(e.t, "admin", granted.Name, "the %s identity must not hold the admin role", role)
		}
		session.userID = user.ID
		session.projectID = project.ID
		e.normalizer.Alias(user.ID, role+"-user")
		e.normalizer.Alias(project.ID, role+"-project")
		e.normalizer.Alias(user.Name, role+"-name")
		e.normalizer.Alias(project.Name, role+"-name")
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
	e.alt = e.session(credentials, "alt")
	return e.alt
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
