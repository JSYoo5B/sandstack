package keymanager

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

const (
	orderFailure       = "Process TypeOrder failure seen - please contact site administrator."
	orderIssue         = "Process TypeOrder issue seen - "
	storeUnsupported   = "Secret generate supported plugin not found."
	keyUnsupported     = "Requested algorithm is not supported"
	orderSubStatus     = "Unknown"
	defaultContentType = "application/octet-stream"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/interface/secret_store.py#L290-L322
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/crypto/base.py#L55-L66
var (
	storeAlgorithms = []string{
		"aes", "des", "desede", "hmacsha1", "hmacsha256", "hmacsha384", "hmacsha512",
		"diffie_hellman", "dsa", "rsa", "ec", "mldsa", "mlkem",
	}
	symmetricAlgorithms = []string{"aes", "des", "hmacsha1", "hmacsha256", "hmacsha384", "hmacsha512"}
	symmetricKeyLengths = []int{64, 128, 192, 256}
)

// CreateOrder processes the order at once unless orders are held, in which
// case it stays PENDING until FinishOrder.
func (s *Service) CreateOrder(order domain.Order) domain.Order {
	s.mu.Lock()
	defer s.mu.Unlock()

	order = order.Clone()
	order.ID = s.newID()
	order.Status = domain.StatusPending
	order.CreatedAt = s.timestamp()
	order.UpdatedAt = order.CreatedAt
	s.orders = append(s.orders, &order)
	if !s.holdOrders {
		s.process(&order)
	}
	return order.Clone()
}

// Order returns an order of the project.
func (s *Service) Order(projectID, id string) (domain.Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, err := s.findOrder(id)
	if err != nil || order.ProjectID != projectID {
		return domain.Order{}, ErrOrderNotFound
	}
	return order.Clone(), nil
}

func (s *Service) findOrder(id string) (*domain.Order, error) {
	for _, order := range s.orders {
		if order.ID == id {
			return order, nil
		}
	}
	return nil, ErrOrderNotFound
}

// Orders lists the project's orders in creation order.
func (s *Service) Orders(projectID string) []domain.Order {
	s.mu.Lock()
	defer s.mu.Unlock()

	var listed []*domain.Order
	for _, order := range s.orders {
		if order.ProjectID == projectID {
			listed = append(listed, order)
		}
	}
	return cloneAll(listed)
}

// DeleteOrder deletes an order and keeps the secret it generated.
func (s *Service) DeleteOrder(projectID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, err := s.findOrder(id)
	if err != nil || order.ProjectID != projectID {
		return ErrOrderNotFound
	}
	s.orders = slices.DeleteFunc(s.orders, func(other *domain.Order) bool { return other == order })
	return nil
}

// HoldOrders keeps new orders PENDING while hold is set. Orders that are
// already held stay so when it is cleared.
func (s *Service) HoldOrders(hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdOrders = hold
}

// FinishOrder processes a pending order, or fails it as an unexpected error would.
func (s *Service) FinishOrder(id string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, err := s.findOrder(id)
	if err != nil {
		return err
	}
	if order.Status != domain.StatusPending {
		return ErrOrderNotPending
	}
	if failed {
		s.failOrder(order, http.StatusInternalServerError, orderFailure)
		return nil
	}
	s.process(order)
	return nil
}

func (s *Service) process(order *domain.Order) {
	spec := order.Spec
	algorithm := strings.ToLower(spec.Algorithm)
	switch {
	case order.Type != domain.OrderKey, !slices.Contains(storeAlgorithms, algorithm):
		s.failOrder(order, http.StatusBadRequest, orderIssue+storeUnsupported+".")
		return
	case !slices.Contains(symmetricAlgorithms, algorithm):
		s.failOrder(order, http.StatusBadRequest, orderIssue+keyUnsupported+".")
		return
	case !slices.Contains(symmetricKeyLengths, effectiveBits(spec)):
		s.failOrder(order, http.StatusInternalServerError, orderFailure)
		return
	}
	key := make([]byte, spec.BitLength/8)
	if _, err := io.ReadFull(s.random, key); err != nil {
		s.failOrder(order, http.StatusInternalServerError, orderFailure)
		return
	}
	contentType := spec.ContentType
	if contentType == "" {
		contentType = defaultContentType
	}
	secret := s.addSecret(domain.Secret{
		ProjectID:   order.ProjectID,
		CreatorID:   order.CreatorID,
		Name:        spec.Name,
		Type:        domain.SecretTypeSymmetric,
		Algorithm:   &spec.Algorithm,
		Mode:        spec.Mode,
		BitLength:   &spec.BitLength,
		Expiration:  spec.Expiration,
		ContentType: contentType,
		Payload:     key,
	})
	order.Status = domain.StatusActive
	order.SecretID = secret.ID
	order.SubStatus, order.SubStatusMessage = orderSubStatus, orderSubStatus
	order.UpdatedAt = s.timestamp()
}

// effectiveBits halves an XTS key, which is two keys of the algorithm's length.
func effectiveBits(spec domain.KeySpec) int {
	if spec.Mode == nil || !strings.EqualFold(*spec.Mode, "xts") {
		return spec.BitLength
	}
	if spec.BitLength%2 != 0 {
		return 0
	}
	return spec.BitLength / 2
}

func (s *Service) failOrder(order *domain.Order, status int, reason string) {
	order.Status = domain.StatusError
	order.ErrorStatusCode = strconv.Itoa(status)
	order.ErrorReason = reason
	order.UpdatedAt = s.timestamp()
}
