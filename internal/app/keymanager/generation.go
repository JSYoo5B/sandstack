package keymanager

import (
	"context"
	"io"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// generatesSlowly reports whether the keys can take longer than a client should
// wait for a response. Barbican generates the keys of every order in a worker.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/orders.py#L199-L208
func generatesSlowly(order domain.Order) bool {
	slowBits := map[string][]int{"rsa": {4096}, "dsa": {2048, 4096}}[strings.ToLower(order.Spec.Algorithm)]
	return order.Type == domain.OrderAsymmetric && slices.Contains(slowBits, order.Spec.BitLength)
}

// generationLane is a queue of orders whose key pairs are generated one at a
// time. Many orders of one project then neither occupy every processor nor
// delay those of another project. The slow ones do not delay the others.
type generationLane struct {
	projectID string
	slow      bool
}

// generationSlot returns the slot that the running generation of the lane
// holds. The caller holds the lock.
func (s *Service) generationSlot(lane generationLane) chan struct{} {
	slot, found := s.generationSlots[lane]
	if !found {
		slot = make(chan struct{}, 1)
		s.generationSlots[lane] = slot
	}
	return slot
}

// startGeneration generates the keys of a pending order in the background,
// unless that has already started. The caller holds the lock.
func (s *Service) startGeneration(order domain.Order) {
	if _, started := s.generations[order.ID]; started {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.generations[order.ID] = cancel
	slot := s.generationSlot(generationLane{order.ProjectID, true})
	go func() {
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		case <-ctx.Done():
			return
		}
		keys, fault := generate(cancelableReader{ctx, s.random}, order)
		// The order may be gone, or another may have its ID after a reset.
		_ = s.changePendingOrder(order.ID, func(order *domain.Order) {
			if ctx.Err() == nil {
				s.cancelGeneration(order.ID)
				s.finishOrder(order, keys, fault)
			}
		})
	}()
}

// cancelGeneration makes a generation in the background stop without a result.
// The caller holds the lock.
func (s *Service) cancelGeneration(orderID string) {
	if cancel, started := s.generations[orderID]; started {
		cancel()
		delete(s.generations, orderID)
	}
}

// cancelableReader fails once its context ends, which stops the search for
// primes that reads from it.
type cancelableReader struct {
	ctx    context.Context
	random io.Reader
}

func (r cancelableReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.random.Read(p)
}
