package keymanager_test

import (
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// blockedRandom holds every read until release is closed, and then fails it.
type blockedRandom struct {
	reads   atomic.Int32
	release chan struct{}
}

func (r *blockedRandom) Read([]byte) (int, error) {
	r.reads.Add(1)
	<-r.release
	return 0, errors.New("no randomness")
}

func slowKeyPairOrder() domain.Order {
	return domain.Order{
		ProjectID: project, CreatorID: "creator", Type: domain.OrderAsymmetric,
		Spec: domain.KeySpec{Algorithm: "DSA", BitLength: 4096},
	}
}

func newBlockedService() (*app.Service, *blockedRandom) {
	random := &blockedRandom{release: make(chan struct{})}
	next := 0
	return app.New(time.Now, func() string {
		next++
		return strconv.Itoa(next)
	}, random), random
}

func TestSlowKeyPairsAreGeneratedOneAtATimeAfterTheirOrders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service, random := newBlockedService()

		first := service.CreateOrder(slowKeyPairOrder())
		second := service.CreateOrder(slowKeyPairOrder())
		require.NoError(t, service.FinishOrder(second.ID, false))
		synctest.Wait()

		assert.Equal(t, domain.StatusPending, first.Status)
		assert.Equal(t, domain.StatusPending, second.Status)
		assert.Equal(t, int32(1), random.reads.Load())

		close(random.release)
		synctest.Wait()

		assert.Greater(t, random.reads.Load(), int32(1))
		for _, order := range service.Orders(project) {
			assert.Equal(t, domain.StatusError, order.Status)
			assert.Equal(t, "500", order.ErrorStatusCode)
		}
	})
}

func TestAnEndedOrderIgnoresItsKeyGeneration(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *app.Service, string){
		"deleted": func(t *testing.T, service *app.Service, id string) {
			require.NoError(t, service.DeleteOrder(project, id))
		},
		"failed": func(t *testing.T, service *app.Service, id string) {
			require.NoError(t, service.FinishOrder(id, true))
		},
		"reset": func(_ *testing.T, service *app.Service, _ string) { service.Reset() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				service, random := newBlockedService()
				generating := service.CreateOrder(slowKeyPairOrder())
				synctest.Wait()
				waiting := service.CreateOrder(slowKeyPairOrder())

				end(t, service, generating.ID)
				if name != "reset" {
					end(t, service, waiting.ID)
				}
				ended := service.Orders(project)
				close(random.release)
				synctest.Wait()

				assert.Equal(t, ended, service.Orders(project))
				assert.Equal(t, int32(1), random.reads.Load())
			})
		})
	}
}

func TestAKeyGenerationFromBeforeAResetLeavesANewOrderWithTheSameIDAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		random := &blockedRandom{release: make(chan struct{})}
		service := app.New(time.Now, func() string { return "same" }, random)
		service.CreateOrder(slowKeyPairOrder())
		synctest.Wait()

		service.Reset()
		service.HoldOrders(true)
		held := service.CreateOrder(slowKeyPairOrder())
		close(random.release)
		synctest.Wait()

		order, err := service.Order(project, held.ID)
		require.NoError(t, err)
		assert.Equal(t, domain.StatusPending, order.Status)
	})
}

func TestKeyPairsAreGeneratedOneAtATimeInEachProject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service, random := newBlockedService()
		create := func(project string, bits int) {
			order := slowKeyPairOrder()
			order.ProjectID, order.Spec.BitLength = project, bits
			go service.CreateOrder(order)
		}

		for range 3 {
			create("one", 1024)
			create("one", 2048)
		}
		synctest.Wait()
		assert.Equal(t, int32(2), random.reads.Load())

		create("two", 1024)
		create("two", 4096)
		synctest.Wait()
		assert.Equal(t, int32(4), random.reads.Load())

		close(random.release)
		synctest.Wait()

		for _, project := range []string{"one", "two"} {
			for _, order := range service.Orders(project) {
				assert.Equal(t, domain.StatusError, order.Status)
			}
		}
	})
}
