package keymanager

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

func (s *Service) CreateSecret(secret domain.Secret) domain.Secret {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.addSecret(secret)
}

func (s *Service) addSecret(secret domain.Secret) domain.Secret {
	secret = secret.Clone()
	secret.ID = s.newID()
	secret.CreatedAt = s.timestamp()
	secret.UpdatedAt = secret.CreatedAt
	if secret.Type == "" {
		secret.Type = domain.SecretTypeOpaque
	}
	s.secrets = append(s.secrets, &secret)
	return secret.Clone()
}

// Secret returns a secret of any project. An expired secret is not found.
func (s *Service) Secret(id string) (domain.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	secret, err := s.findSecret(id)
	if err != nil {
		return domain.Secret{}, err
	}
	return secret.Clone(), nil
}

func (s *Service) findSecret(id string) (*domain.Secret, error) {
	now := s.now()
	for _, secret := range s.secrets {
		if secret.ID == id && !secret.Expired(now) {
			return secret, nil
		}
	}
	return nil, ErrSecretNotFound
}

func (s *Service) hasProjectSecret(projectID, id string) bool {
	secret, err := s.findSecret(id)
	return err == nil && secret.ProjectID == projectID
}

// Secrets lists the project's secrets in creation order.
func (s *Service) Secrets(projectID string) []domain.Secret {
	return s.listSecrets(func(secret *domain.Secret) bool { return secret.ProjectID == projectID })
}

// SharedSecrets lists the secrets of any project whose ACL names the user.
func (s *Service) SharedSecrets(userID string) []domain.Secret {
	return s.listSecrets(func(secret *domain.Secret) bool {
		return secret.ACL != nil && slices.Contains(secret.ACL.Users, userID)
	})
}

func (s *Service) listSecrets(include func(*domain.Secret) bool) []domain.Secret {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	var listed []*domain.Secret
	for _, secret := range s.secrets {
		if !secret.Expired(now) && include(secret) {
			listed = append(listed, secret)
		}
	}
	return cloneAll(listed)
}

// StorePayload completes a secret that was created without a payload.
func (s *Service) StorePayload(id, contentType string, payload domain.Payload) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		if secret.HasPayload() {
			return ErrSecretHasPayload
		}
		secret.ContentType = contentType
		secret.Payload = slices.Clone(payload)
		secret.UpdatedAt = s.timestamp()
		return nil
	})
}

// DeleteSecret also removes the secret from the containers that refer to it.
func (s *Service) DeleteSecret(id string, keepConsumed bool) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		if keepConsumed && len(secret.Consumers) > 0 {
			return ErrSecretHasConsumers
		}
		s.leftovers.ofSecrets = leaveConsumers(s.leftovers.ofSecrets, secret.Consumers,
			func(consumer domain.SecretConsumer) string { return consumer.ProjectID })
		s.secrets = slices.DeleteFunc(s.secrets, func(other *domain.Secret) bool { return other == secret })
		for _, container := range s.containers {
			container.Secrets = slices.DeleteFunc(container.Secrets, func(reference domain.SecretReference) bool {
				return reference.SecretID == id
			})
		}
		return nil
	})
}

func (s *Service) ReplaceSecretMetadata(id string, metadata map[string]string) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		secret.Metadata = domain.Secret{Metadata: metadata}.Clone().Metadata
		return nil
	})
}

func (s *Service) CreateSecretMetadatum(id, key, value string) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		if _, exists := secret.Metadata[key]; exists {
			return ErrMetadatumExists
		}
		if secret.Metadata == nil {
			secret.Metadata = map[string]string{}
		}
		secret.Metadata[key] = value
		return nil
	})
}

func (s *Service) UpdateSecretMetadatum(id, key, value string) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		if _, exists := secret.Metadata[key]; !exists {
			return ErrMetadatumNotFound
		}
		secret.Metadata[key] = value
		return nil
	})
}

func (s *Service) DeleteSecretMetadatum(id, key string) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		delete(secret.Metadata, key)
		return nil
	})
}

// SetSecretACL replaces the ACL, or merges the change into it.
func (s *Service) SetSecretACL(id string, change domain.ACLChange, replace bool) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		now := s.timestamp()
		secret.ACL, secret.UpdatedAt = applyACL(secret.ACL, change, replace, now), now
		return nil
	})
}

func (s *Service) DeleteSecretACL(id string) error {
	return s.changeSecret(id, func(secret *domain.Secret) error {
		secret.ACL = nil
		return nil
	})
}

// AddSecretConsumer registers a consumer once, however often it is added.
func (s *Service) AddSecretConsumer(id string, consumer domain.SecretConsumer) (domain.Secret, error) {
	var changed domain.Secret
	err := s.changeSecret(id, func(secret *domain.Secret) error {
		if secretConsumerIndex(secret, consumer) < 0 {
			consumer.ID = s.newID()
			consumer.CreatedAt = s.timestamp()
			consumer.UpdatedAt = consumer.CreatedAt
			secret.Consumers = append(secret.Consumers, consumer)
			secret.UpdatedAt = consumer.CreatedAt
		}
		changed = secret.Clone()
		return nil
	})
	return changed, err
}

// RemoveSecretConsumer lets the project that registered the consumer or owns
// the secret remove it. The project is taken from consumer.
func (s *Service) RemoveSecretConsumer(id string, consumer domain.SecretConsumer) (domain.Secret, error) {
	var changed domain.Secret
	err := s.changeSecret(id, func(secret *domain.Secret) error {
		index := secretConsumerIndex(secret, consumer)
		if index < 0 {
			return ErrConsumerNotFound
		}
		if secret.Consumers[index].ProjectID != consumer.ProjectID && secret.ProjectID != consumer.ProjectID {
			return ErrConsumerOwnershipMismatch
		}
		secret.Consumers = slices.Delete(secret.Consumers, index, index+1)
		changed = secret.Clone()
		return nil
	})
	return changed, err
}

func secretConsumerIndex(secret *domain.Secret, consumer domain.SecretConsumer) int {
	return slices.IndexFunc(secret.Consumers, func(other domain.SecretConsumer) bool {
		return other.Service == consumer.Service && other.ResourceType == consumer.ResourceType &&
			other.ResourceID == consumer.ResourceID
	})
}

func (s *Service) changeSecret(id string, change func(*domain.Secret) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	secret, err := s.findSecret(id)
	if err != nil {
		return err
	}
	return change(secret)
}
