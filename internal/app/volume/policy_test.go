package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/volume"
)

func newVolumePolicy(t *testing.T) *volume.Policy {
	t.Helper()
	policy, err := volume.NewPolicy()
	require.NoError(t, err)
	return policy
}

func projectCredentials(projectID string, roles ...string) volume.Credentials {
	return volume.Credentials{UserID: "user", ProjectID: projectID, Roles: roles}
}

func TestVolumePolicyGrantsProjectPersonas(t *testing.T) {
	policy := newVolumePolicy(t)

	for _, test := range []struct {
		name        string
		credentials volume.Credentials
		read, write bool
	}{
		{"member and reader", projectCredentials("p1", "member", "reader"), true, true},
		{"reader only", projectCredentials("p1", "reader"), true, false},
		{"member without reader", projectCredentials("p1", "member"), false, true},
		{"no roles", projectCredentials("p1"), false, false},
		{"other project reader and member", projectCredentials("p2", "member", "reader"), false, false},
		{"other project admin", projectCredentials("p2", "admin"), true, true},
		{"mixed case admin", projectCredentials("p2", "Admin"), true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			readErr := policy.Authorize(test.credentials, "volume:get", "p1")
			writeErr := policy.Authorize(test.credentials, "volume:create", "p1")

			assert.Equal(t, test.read, readErr == nil, "%v", readErr)
			assert.Equal(t, test.write, writeErr == nil, "%v", writeErr)
		})
	}
}

func TestVolumePolicyAdminAPIRequiresAdminRole(t *testing.T) {
	policy := newVolumePolicy(t)

	for _, test := range []struct {
		name        string
		credentials volume.Credentials
		allowed     bool
	}{
		{"project admin", projectCredentials("p1", "admin"), true},
		{"system admin", volume.Credentials{UserID: "user", System: true, Roles: []string{"admin"}}, true},
		{"manager", projectCredentials("p1", "manager", "member", "reader"), false},
		{"service", projectCredentials("p1", "service"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := policy.Authorize(test.credentials, "volume:force_delete", "p1")

			assert.Equal(t, test.allowed, err == nil, "%v", err)
			assert.Equal(t, test.allowed, policy.IsAdmin(test.credentials))
		})
	}
}

func TestVolumePolicyRefusalNamesTheRule(t *testing.T) {
	policy := newVolumePolicy(t)

	err := policy.Authorize(projectCredentials("p1", "reader"), "volume:update", "p1")

	require.ErrorIs(t, err, volume.ErrPolicyForbidden)
	var refusal volume.PolicyError
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, "volume:update", refusal.Action)
	assert.Equal(t, "Policy doesn't allow volume:update to be performed.", err.Error())
}

func TestVolumePolicyRefusesUnregisteredRules(t *testing.T) {
	policy := newVolumePolicy(t)

	err := policy.Authorize(projectCredentials("p1", "admin"), "volume:unknown", "p1")

	assert.ErrorIs(t, err, volume.ErrPolicyForbidden)
}

func TestVolumePolicySystemReaderIsNotGrantedProjectReads(t *testing.T) {
	policy := newVolumePolicy(t)
	system := volume.Credentials{UserID: "user", System: true, Roles: []string{"reader"}}

	err := policy.Authorize(system, "volume:get_all", "p1")

	assert.ErrorIs(t, err, volume.ErrPolicyForbidden)
}
