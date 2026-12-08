package identity

import (
	"encoding/hex"
	"fmt"
	"io"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) CreateConsumer(
	token string, body map[string]any, check func() error,
) (domain.Consumer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:create_consumer"}); err != nil {
		return domain.Consumer{}, err
	}
	if check != nil {
		if err := check(); err != nil {
			return domain.Consumer{}, err
		}
	}
	id, err := s.newConsumerKey()
	if err != nil {
		return domain.Consumer{}, err
	}
	secret, err := s.newConsumerKey()
	if err != nil {
		return domain.Consumer{}, err
	}
	record := domain.Consumer{ID: id, Secret: secret, Extra: domain.Attributes{}}
	applyConsumerAttributes(&record, body)
	if err := validateConsumerDescription(record.Description); err != nil {
		return domain.Consumer{}, err
	}
	if !s.resources.CreateConsumer(record) {
		return domain.Consumer{}, ErrUnexpected
	}
	return record, nil
}

func (s *Service) ListConsumers(token string) ([]domain.Consumer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:list_consumers"}); err != nil {
		return nil, err
	}
	records := s.resources.ListConsumers()
	if records == nil {
		records = []domain.Consumer{}
	}
	for i := range records {
		records[i] = records[i].WithoutSecret()
	}
	return records, nil
}

func (s *Service) GetConsumer(token, id string) (domain.Consumer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_consumer"}); err != nil {
		return domain.Consumer{}, err
	}
	record, found := s.resources.GetConsumer(id)
	if !found {
		return domain.Consumer{}, consumerMissing()
	}
	return record.WithoutSecret(), nil
}

func (s *Service) UpdateConsumer(
	token, id string, body map[string]any, check func() error,
) (domain.Consumer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:update_consumer"}); err != nil {
		return domain.Consumer{}, err
	}
	if check != nil {
		if err := check(); err != nil {
			return domain.Consumer{}, err
		}
	}
	if value := body["id"]; value != nil {
		if supplied, ok := value.(string); !ok || supplied != id {
			return domain.Consumer{}, ValidationError{Message: "Cannot change ID"}
		}
	}
	record, found := s.resources.GetConsumer(id)
	if !found {
		return domain.Consumer{}, consumerMissing()
	}
	applyConsumerAttributes(&record, body)
	if err := validateConsumerDescription(record.Description); err != nil {
		return domain.Consumer{}, err
	}
	if !s.resources.UpdateConsumer(record) {
		return domain.Consumer{}, consumerMissing()
	}
	return record.WithoutSecret(), nil
}

func (s *Service) DeleteConsumer(token, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:delete_consumer"}); err != nil {
		return err
	}
	if !s.resources.DeleteConsumer(id) {
		return consumerMissing()
	}
	return nil
}

func (s *Service) newConsumerKey() (string, error) {
	if s.entropy == nil {
		return "", ErrResourceGeneration
	}
	var bytes [16]byte
	if _, err := io.ReadFull(s.entropy, bytes[:]); err != nil {
		return "", ErrResourceGeneration
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return hex.EncodeToString(bytes[:]), nil
}

func applyConsumerAttributes(record *domain.Consumer, body map[string]any) {
	for key, value := range body {
		switch key {
		case "id", "secret", "extra":
		case "description":
			record.Description = nil
			if text, ok := value.(string); ok {
				record.Description = &text
			}
		default:
			record.Extra[key] = value
		}
	}
	// Input and output values are detached from the repository and each other.
	*record = record.Clone()
}

func validateConsumerDescription(description *string) error {
	if description != nil && utf8.RuneCountInString(*description) > 64 {
		return ValidationError{Message: fmt.Sprintf(
			"String length exceeded. The length of string '%s' exceeds the limit of column description(CHAR(64)).",
			*description,
		)}
	}
	return nil
}

func consumerMissing() error { return MissingError{Message: "Consumer not found"} }
