package identity_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	memory "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthReceiptStorageDetachesMethodsAndClearsWithoutUserForeignKey(t *testing.T) {
	resources := memory.NewResources()
	record := domain.AuthReceiptRecord{
		ID: "receipt", UserID: "user", Methods: []string{"password"},
		IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Minute),
	}
	require.True(t, resources.CreateAuthReceipt(record))
	record.Methods[0] = "caller"

	stored, found := resources.GetAuthReceipt(record.ID)
	require.True(t, found)
	assert.Equal(t, []string{"password"}, stored.Methods)
	stored.Methods[0] = "changed"
	again, found := resources.GetAuthReceipt(record.ID)
	require.True(t, found)
	assert.Equal(t, []string{"password"}, again.Methods)
	require.True(t, resources.CreateUser(domain.UserRecord{ID: "user", Name: "user", DomainID: "domain"}))
	require.True(t, resources.DeleteUser("user"))
	_, found = resources.GetAuthReceipt(record.ID)
	assert.True(t, found)

	resources.Clear()
	_, found = resources.GetAuthReceipt(record.ID)
	assert.False(t, found)
}

func TestAuthReceiptStorageRejectsConcurrentDuplicateIDs(t *testing.T) {
	resources := memory.NewResources()
	var wins atomic.Int32
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if resources.CreateAuthReceipt(domain.AuthReceiptRecord{ID: "same", UserID: "user"}) {
				wins.Add(1)
			}
		})
	}
	group.Wait()
	assert.EqualValues(t, 1, wins.Load())
	assert.False(t, resources.CreateAuthReceipt(domain.AuthReceiptRecord{}))
}
