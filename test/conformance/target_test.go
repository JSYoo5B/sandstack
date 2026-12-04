package conformance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

type Operation string

const (
	VolumeCreate   Operation = "volume-create"
	VolumeExtend   Operation = "volume-extend"
	SnapshotCreate Operation = "snapshot-create"
)

var sandstackCompletions = map[Operation]string{
	VolumeCreate:   "/_sandstack/volume/volumes/%s/complete-create",
	VolumeExtend:   "/_sandstack/volume/volumes/%s/complete-extend",
	SnapshotCreate: "/_sandstack/volume/snapshots/%s/complete-create",
}

type target struct {
	config  TargetConfig
	primary Credentials
	control *sandstackControl
}

type sandstackControl struct {
	origin string
	token  string
	client *http.Client
}

func openTarget(t *testing.T, config TargetConfig) *target {
	t.Helper()
	if config.InProcess() {
		return startInProcess(t, config)
	}

	primary, err := CloudCredentials(config.Cloud)
	require.NoError(t, err)
	opened := &target{config: config, primary: primary}
	if config.AdminToken != "" {
		endpoint, err := url.Parse(primary.Auth.IdentityEndpoint)
		require.NoError(t, err)
		opened.control = &sandstackControl{
			origin: endpoint.Scheme + "://" + endpoint.Host,
			token:  config.AdminToken,
			client: &http.Client{Transport: transport(primary)},
		}
	}
	return opened
}

func startInProcess(t *testing.T, config TargetConfig) *target {
	t.Helper()
	password := randomText(t, "password-")
	adminToken := randomText(t, "admin-")
	handler, err := server.New(server.Config{
		Username:    "conformance-user",
		Password:    password,
		ProjectName: "conformance-project",
		AdminToken:  adminToken,
	})
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)

	return &target{
		config: config,
		primary: Credentials{
			Auth: gophercloud.AuthOptions{
				IdentityEndpoint: instance.URL + "/identity/v3",
				Username:         "conformance-user",
				Password:         password,
				TenantName:       "conformance-project",
				DomainID:         "default",
			},
			Endpoint: gophercloud.EndpointOpts{Region: "RegionOne"},
		},
		control: &sandstackControl{origin: instance.URL, token: adminToken, client: instance.Client()},
	}
}

func transport(credentials Credentials) http.RoundTripper {
	if credentials.TLS == nil {
		return http.DefaultTransport
	}
	cloned := http.DefaultTransport.(*http.Transport).Clone()
	cloned.TLSClientConfig = credentials.TLS
	return cloned
}

func (t *target) complete(ctx context.Context, operation Operation, id string) error {
	if t.control == nil {
		return nil
	}
	pattern, ok := sandstackCompletions[operation]
	if !ok {
		return fmt.Errorf("no SandStack completion for %s", operation)
	}
	_, err := t.control.send(ctx, http.MethodPut, fmt.Sprintf(pattern, url.PathEscape(id)), nil, http.StatusNoContent)
	return err
}

func (t *target) secondIdentity(ctx context.Context, run string) (Credentials, func(context.Context) error, error) {
	if t.config.AltCloud != "" {
		credentials, err := CloudCredentials(t.config.AltCloud)
		return credentials, func(context.Context) error { return nil }, err
	}
	if t.control == nil {
		return Credentials{}, nil, fmt.Errorf("target %s has no way to provide a second identity", t.config.Label())
	}

	password := hex.EncodeToString(randomBytes(16))
	request := map[string]any{"fixture": map[string]string{
		"username":     "conformance-alt-" + run,
		"password":     password,
		"project_name": "conformance-alt-" + run,
	}}
	body, err := t.control.send(ctx, http.MethodPost, "/_sandstack/identity/fixtures", request, http.StatusCreated)
	if err != nil {
		return Credentials{}, nil, err
	}
	var created struct {
		Fixture struct {
			UserID string `json:"user_id"`
		} `json:"fixture"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return Credentials{}, nil, err
	}

	credentials := t.primary
	credentials.Auth.Username = "conformance-alt-" + run
	credentials.Auth.UserID = ""
	credentials.Auth.Password = password
	credentials.Auth.TenantName = "conformance-alt-" + run
	credentials.Auth.TenantID = ""
	credentials.Auth.DomainName = ""
	credentials.Auth.DomainID = "default"
	remove := func(ctx context.Context) error {
		_, err := t.control.send(ctx, http.MethodDelete,
			"/_sandstack/identity/fixtures/"+url.PathEscape(created.Fixture.UserID), nil, http.StatusNoContent)
		return err
	}
	return credentials, remove, nil
}

func (c *sandstackControl) send(ctx context.Context, method, path string, payload any, expected int) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-SandStack-Admin-Token", c.token)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != expected {
		return nil, fmt.Errorf("SandStack control %s %s returned %d", method, path, response.StatusCode)
	}
	return data, nil
}

func randomBytes(size int) []byte {
	buffer := make([]byte, size)
	_, _ = rand.Read(buffer)
	return buffer
}

func randomText(t *testing.T, prefix string) string {
	t.Helper()
	return prefix + hex.EncodeToString(randomBytes(12))
}

func getenv(name string) string {
	return os.Getenv(name)
}
