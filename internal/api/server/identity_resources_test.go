package server_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	memoryidentity "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

func TestMemoryIdentityResourcesImplementTheRepository(t *testing.T) {
	var repository appidentity.ResourceRepository = memoryidentity.NewResources()

	assert.Empty(t, repository.ListDomains())
}
