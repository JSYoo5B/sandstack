package identity_test

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDomainConfigSnapshotsDetachArbitraryJSONAndDomainDeletionClearsSecrets(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateDomain(domain.DomainRecord{ID: "domain", Name: "domain"}))
	config := domain.DomainConfig{"ldap": map[string]any{
		"password": []any{map[string]any{"key": "original"}}, "url": nil,
	}}
	resources.SetDomainConfig("domain", config)
	config["ldap"].(map[string]any)["password"].([]any)[0].(map[string]any)["key"] = "caller"
	first := resources.GetDomainConfig("domain")
	assert.Equal(t, "original", first["ldap"].(map[string]any)["password"].([]any)[0].(map[string]any)["key"])
	first["ldap"].(map[string]any)["password"].([]any)[0].(map[string]any)["key"] = "reader"
	second := resources.GetDomainConfig("domain")
	assert.Equal(t, "original", second["ldap"].(map[string]any)["password"].([]any)[0].(map[string]any)["key"])
	require.True(t, resources.DeleteDomain("domain"))
	assert.Empty(t, resources.GetDomainConfig("domain"))
	resources.SetDomainConfig("another", config)
	resources.Clear()
	assert.Empty(t, resources.GetDomainConfig("another"))
}
