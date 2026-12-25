package conformance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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
	BackupCreate   Operation = "backup-create"
	BackupRestore  Operation = "backup-restore"
	ServerAction   Operation = "server-action"
	ServerFailure  Operation = "server-action-failure"
)

var sandstackCompletions = map[Operation]string{
	VolumeCreate:   "/_sandstack/volume/volumes/%s/complete-create",
	VolumeExtend:   "/_sandstack/volume/volumes/%s/complete-extend",
	SnapshotCreate: "/_sandstack/volume/snapshots/%s/complete-create",
	BackupCreate:   "/_sandstack/volume/backups/%s/complete-create",
	BackupRestore:  "/_sandstack/volume/backups/%s/complete-restore",
	ServerAction:   "/_sandstack/compute/servers/%s/complete-action",
	ServerFailure:  "/_sandstack/compute/servers/%s/fail-action",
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

		LoadBalancer: true,
		DNS:          true,
		KeyManager:   true,
		Placement:    true,
		BareMetal:    true,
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

func (t *target) holdActions(ctx context.Context, method string) error {
	_, err := t.control.send(ctx, method, "/_sandstack/compute/hold-actions", nil, http.StatusNoContent)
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

	body, err := t.control.send(ctx, http.MethodPost, "/_sandstack/identity/admin-token", nil, http.StatusCreated)
	if err != nil {
		return Credentials{}, nil, err
	}
	var admin struct {
		Token struct {
			ID    string `json:"id"`
			Roles []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"roles"`
		} `json:"token"`
	}
	if err := json.Unmarshal(body, &admin); err != nil {
		return Credentials{}, nil, err
	}
	identity := strings.TrimSuffix(t.primary.Auth.IdentityEndpoint, "/")
	keystone := func(ctx context.Context, method, path string, payload any, expected int) ([]byte, error) {
		return t.control.do(ctx, method, identity+path, "X-Auth-Token", admin.Token.ID, payload, expected)
	}

	name := "conformance-alt-" + run
	password := hex.EncodeToString(randomBytes(16))
	var project, user struct {
		ID string `json:"id"`
	}
	body, err = keystone(ctx, http.MethodPost, "/projects",
		map[string]any{"project": map[string]any{"name": name, "domain_id": "default"}}, http.StatusCreated)
	if err != nil {
		return Credentials{}, nil, err
	}
	if err := json.Unmarshal(body, &struct {
		Project any `json:"project"`
	}{Project: &project}); err != nil {
		return Credentials{}, nil, err
	}
	removeProject := func(ctx context.Context) error {
		_, err := keystone(ctx, http.MethodDelete, "/projects/"+url.PathEscape(project.ID), nil, http.StatusNoContent)
		return err
	}
	body, err = keystone(ctx, http.MethodPost, "/users", map[string]any{"user": map[string]any{
		"name": name, "domain_id": "default", "password": password, "default_project_id": project.ID,
	}}, http.StatusCreated)
	if err != nil {
		return Credentials{}, nil, errors.Join(err, removeProject(ctx))
	}
	if err := json.Unmarshal(body, &struct {
		User any `json:"user"`
	}{User: &user}); err != nil {
		return Credentials{}, nil, errors.Join(err, removeProject(ctx))
	}
	remove := func(ctx context.Context) error {
		_, err := keystone(ctx, http.MethodDelete, "/users/"+url.PathEscape(user.ID), nil, http.StatusNoContent)
		return errors.Join(err, removeProject(ctx))
	}
	member := ""
	for _, role := range admin.Token.Roles {
		if role.Name == "member" {
			member = role.ID
		}
	}
	_, err = keystone(ctx, http.MethodPut, "/projects/"+url.PathEscape(project.ID)+"/users/"+
		url.PathEscape(user.ID)+"/roles/"+url.PathEscape(member), nil, http.StatusNoContent)
	if err != nil {
		return Credentials{}, nil, errors.Join(err, remove(ctx))
	}

	credentials := t.primary
	credentials.Auth.Username = name
	credentials.Auth.UserID = ""
	credentials.Auth.Password = password
	credentials.Auth.TenantName = name
	credentials.Auth.TenantID = ""
	credentials.Auth.DomainName = ""
	credentials.Auth.DomainID = "default"
	return credentials, remove, nil
}

type adminScope string

const (
	adminProjectScope adminScope = "project"
	adminSystemScope  adminScope = "system"
)

func (t *target) adminCredentials(ctx context.Context, scope adminScope) (Credentials, bool, error) {
	cloud := t.config.AdminCloud
	if scope == adminSystemScope && t.config.AdminSystemCloud != "" {
		cloud = t.config.AdminSystemCloud
	}
	if cloud != "" {
		credentials, err := CloudCredentials(cloud)
		if err != nil {
			return Credentials{}, false, err
		}
		if scope == adminSystemScope && cloud == t.config.AdminCloud {
			credentials.Auth.TenantID = ""
			credentials.Auth.TenantName = ""
			credentials.Auth.Scope = &gophercloud.AuthScope{System: true}
		}
		return credentials, true, nil
	}
	if t.control == nil {
		return Credentials{}, false, nil
	}

	var payload any
	if scope == adminSystemScope {
		payload = map[string]string{"scope": string(adminSystemScope)}
	}
	body, err := t.control.send(ctx, http.MethodPost, "/_sandstack/identity/admin-token", payload, http.StatusCreated)
	if err != nil {
		return Credentials{}, false, err
	}
	var issued struct {
		Token struct {
			ID string `json:"id"`
		} `json:"token"`
	}
	if err := json.Unmarshal(body, &issued); err != nil {
		return Credentials{}, false, err
	}
	if issued.Token.ID == "" {
		return Credentials{}, false, errors.New("SandStack issued an administrator token without an ID")
	}
	credentials := t.primary
	credentials.Auth = gophercloud.AuthOptions{
		IdentityEndpoint: t.primary.Auth.IdentityEndpoint,
		TokenID:          issued.Token.ID,
	}
	return credentials, true, nil
}

func (c *sandstackControl) send(ctx context.Context, method, path string, payload any, expected int) ([]byte, error) {
	return c.do(ctx, method, c.origin+path, "X-SandStack-Admin-Token", c.token, payload, expected)
}

func (c *sandstackControl) do(
	ctx context.Context, method, target, header, token string, payload any, expected int,
) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set(header, token)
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
		return nil, fmt.Errorf("SandStack %s %s returned %d", method, target, response.StatusCode)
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
