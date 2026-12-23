package share_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appshare "github.com/JSYoo5B/sandstack/internal/app/share"
	domain "github.com/JSYoo5B/sandstack/internal/domain/share"
)

func TestFindShowsAShareAsManilaWould(t *testing.T) {
	service := appshare.New()
	service.Put(domain.Share{ID: "private", ProjectID: "owner"})
	service.Put(domain.Share{ID: "public", ProjectID: "owner", Public: true})

	_, ownerErr := service.Find("owner", false, "private")
	_, otherErr := service.Find("other", false, "private")
	_, adminErr := service.Find("other", true, "private")
	_, publicErr := service.Find("other", false, "public")

	assert.NoError(t, ownerErr)
	assert.ErrorIs(t, otherErr, appshare.ErrShareNotFound)
	assert.NoError(t, adminErr)
	assert.NoError(t, publicErr)
}

func TestReplacingAShareKeepsItsAccessRules(t *testing.T) {
	service := appshare.New()
	service.Put(domain.Share{ID: "share", AccessState: domain.AccessActive})
	_, err := service.Allow("share", domain.AccessRule{Type: "ip", To: "127.0.0.1"})
	require.NoError(t, err)

	service.Put(domain.Share{ID: "share", Status: "error", AccessState: domain.AccessError})
	replaced, err := service.Get("share")

	require.NoError(t, err)
	assert.Equal(t, "error", replaced.Status)
	assert.Equal(t, []domain.AccessRule{{Type: "ip", To: "127.0.0.1", State: domain.AccessActive}},
		replaced.AccessRules)
}
