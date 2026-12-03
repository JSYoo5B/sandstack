package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFixtureProjectLookupIsIndependentOfTokens(t *testing.T) {
	service, primary, _, second := newMultiFixtureService(t)

	assert.True(t, service.HasProject(primary.Project.ID))
	assert.True(t, service.HasProject(second.Project.ID))
	assert.False(t, service.HasProject(""))
	assert.False(t, service.HasProject("unknown"))

	service.Reset()

	assert.True(t, service.HasProject(primary.Project.ID))
	assert.False(t, service.HasProject(second.Project.ID))
}
