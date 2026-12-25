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
	symmetricAlgorithms  = []string{"aes", "des", "hmacsha1", "hmacsha256", "hmacsha384", "hmacsha512"}
	symmetricKeyLengths  = []int{64, 128, 192, 256}
	asymmetricAlgorithms = []string{"rsa", "dsa", "ec", "mldsa", "mlkem"}
)

// CreateOrder processes the order before it returns, with two exceptions. An
// order whose keys are slow to generate is still PENDING and finishes in the
// background. While orders are held, one stays PENDING until FinishOrder.
func (s *Service) CreateOrder(order domain.Order) domain.Order {
	created, held := s.addOrder(order)
	if held {
		return created
	}
	// The order may be deleted or finished while its keys are generated.
	_ = s.process(created.ID)
	if processed, err := s.Order(created.ProjectID, created.ID); err == nil {
		return processed
	}
	return created
}

func (s *Service) addOrder(order domain.Order) (domain.Order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	order = order.Clone()
	order.ID = s.newID()
	order.Status = domain.StatusPending
	order.CreatedAt = s.timestamp()
	order.UpdatedAt = order.CreatedAt
	s.orders = append(s.orders, &order)
	return order.Clone(), s.holdOrders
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

// DeleteOrder deletes an order and keeps what it generated.
func (s *Service) DeleteOrder(projectID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, err := s.findOrder(id)
	if err != nil || order.ProjectID != projectID {
		return ErrOrderNotFound
	}
	s.orders = slices.DeleteFunc(s.orders, func(other *domain.Order) bool { return other == order })
	s.cancelGeneration(id)
	return nil
}

// HoldOrders keeps new orders PENDING while hold is set. Orders that are
// already held stay so when it is cleared.
func (s *Service) HoldOrders(hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.holdOrders = hold
}

// FinishOrder processes a pending order as CreateOrder does, or fails it as an
// unexpected error would.
func (s *Service) FinishOrder(id string, failed bool) error {
	if !failed {
		return s.process(id)
	}
	return s.changePendingOrder(id, func(order *domain.Order) {
		s.cancelGeneration(id)
		s.failOrder(order, unexpectedFailure)
	})
}

func (s *Service) changePendingOrder(id string, change func(*domain.Order)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	order, err := s.findOrder(id)
	if err != nil {
		return err
	}
	if order.Status != domain.StatusPending {
		return ErrOrderNotPending
	}
	change(order)
	return nil
}

// orderFault is the reason that Barbican records for a failed order.
type orderFault struct {
	status int
	reason string
}

var (
	unexpectedFailure    = &orderFault{http.StatusInternalServerError, orderFailure}
	unsupportedGenerator = &orderFault{http.StatusBadRequest, orderIssue + storeUnsupported + "."}
	unsupportedAlgorithm = &orderFault{http.StatusBadRequest, orderIssue + keyUnsupported + "."}
)

// process generates the keys without the lock, so that other requests go on.
func (s *Service) process(id string) error {
	var order domain.Order
	var slow bool
	var slot chan struct{}
	err := s.changePendingOrder(id, func(pending *domain.Order) {
		order = pending.Clone()
		if slow = generatesSlowly(order); slow {
			s.startGeneration(order)
		} else if order.Type == domain.OrderAsymmetric {
			slot = s.generationSlot(generationLane{order.ProjectID, false})
		}
	})
	if err != nil || slow {
		return err
	}
	if slot != nil {
		slot <- struct{}{}
		defer func() { <-slot }()
	}
	keys, fault := generate(s.random, order)
	return s.changePendingOrder(id, func(order *domain.Order) { s.finishOrder(order, keys, fault) })
}

func (s *Service) finishOrder(order *domain.Order, keys []generatedKey, fault *orderFault) {
	if fault == nil && order.Spec.UnusableCreator {
		fault = unexpectedFailure
	}
	if fault != nil {
		s.failOrder(order, fault)
		return
	}
	s.completeOrder(order, keys)
}

type generatedKey struct {
	secretType string
	// reference names the key in the container of a key pair.
	reference string
	payload   domain.Payload
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/store_crypto.py
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/crypto/simple_crypto.py#L300-L322
func generate(random io.Reader, order domain.Order) ([]generatedKey, *orderFault) {
	spec := order.Spec
	algorithm := strings.ToLower(spec.Algorithm)
	generated := symmetricAlgorithms
	if order.Type == domain.OrderAsymmetric {
		generated = asymmetricAlgorithms
	}
	switch {
	case !slices.Contains(storeAlgorithms, algorithm):
		return nil, unsupportedGenerator
	case !slices.Contains(generated, algorithm):
		return nil, unsupportedAlgorithm
	}
	if order.Type == domain.OrderAsymmetric {
		return generateOrderedKeyPair(random, algorithm, spec)
	}
	if !slices.Contains(symmetricKeyLengths, effectiveBits(spec)) {
		return nil, unexpectedFailure
	}
	key := make([]byte, spec.BitLength/8)
	if _, err := io.ReadFull(random, key); err != nil {
		return nil, unexpectedFailure
	}
	return []generatedKey{{secretType: domain.SecretTypeSymmetric, payload: key}}, nil
}

func generateOrderedKeyPair(random io.Reader, algorithm string, spec domain.KeySpec) (
	[]generatedKey, *orderFault,
) {
	if spec.UnusablePassphrase {
		return nil, unexpectedFailure
	}
	pair, err := generateKeyPair(random, algorithm, spec.BitLength, spec.Passphrase)
	if err != nil {
		return nil, unexpectedFailure
	}
	keys := []generatedKey{
		{domain.SecretTypePrivate, "private_key", pair.private},
		{domain.SecretTypePublic, "public_key", pair.public},
	}
	if len(spec.Passphrase) > 0 {
		keys = append(keys, generatedKey{domain.SecretTypePassphrase, "private_key_passphrase", spec.Passphrase})
	}
	return keys, nil
}

// completeOrder stores the generated keys. The secrets of a key pair share the
// order's name, algorithm, length and content type.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/resources.py#L203-L261
func (s *Service) completeOrder(order *domain.Order, keys []generatedKey) {
	spec := order.Spec
	contentType := spec.ContentType
	if contentType == "" {
		contentType = defaultContentType
	}
	creatorID := order.CreatorID
	if spec.CreatorID != nil {
		creatorID = *spec.CreatorID
	}
	references := make([]domain.SecretReference, len(keys))
	for i, key := range keys {
		secret := s.addSecret(domain.Secret{
			ProjectID:   order.ProjectID,
			CreatorID:   creatorID,
			Name:        spec.Name,
			Type:        key.secretType,
			Algorithm:   &spec.Algorithm,
			Mode:        spec.Mode,
			BitLength:   &spec.BitLength,
			Expiration:  spec.Expiration,
			ContentType: contentType,
			Payload:     key.payload,
		})
		references[i] = domain.SecretReference{Name: &key.reference, SecretID: secret.ID}
	}
	if order.Type == domain.OrderAsymmetric {
		order.ContainerID = s.addContainer(domain.Container{
			ProjectID: order.ProjectID, CreatorID: creatorID,
			Name: spec.Name, Type: strings.ToLower(spec.Algorithm), Secrets: references,
		}).ID
	} else {
		order.SecretID = references[0].SecretID
	}
	order.Status = domain.StatusActive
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

func (s *Service) failOrder(order *domain.Order, fault *orderFault) {
	order.Status = domain.StatusError
	order.ErrorStatusCode = strconv.Itoa(fault.status)
	order.ErrorReason = fault.reason
	order.UpdatedAt = s.timestamp()
}
