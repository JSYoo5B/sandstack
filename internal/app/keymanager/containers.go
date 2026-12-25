package keymanager

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// CreateContainer requires every referenced secret to be in the container's project.
func (s *Service) CreateContainer(container domain.Container) (domain.Container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, reference := range container.Secrets {
		if !s.hasProjectSecret(container.ProjectID, reference.SecretID) {
			return domain.Container{}, &ReferencedSecretError{Name: reference.Name}
		}
	}
	return s.addContainer(container), nil
}

func (s *Service) addContainer(container domain.Container) domain.Container {
	container = container.Clone()
	container.ID = s.newID()
	container.CreatedAt = s.timestamp()
	container.UpdatedAt = container.CreatedAt
	s.containers = append(s.containers, &container)
	return container.Clone()
}

// Container returns a container of any project.
func (s *Service) Container(id string) (domain.Container, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	container, err := s.findContainer(id)
	if err != nil {
		return domain.Container{}, err
	}
	return container.Clone(), nil
}

func (s *Service) findContainer(id string) (*domain.Container, error) {
	for _, container := range s.containers {
		if container.ID == id {
			return container, nil
		}
	}
	return nil, ErrContainerNotFound
}

// Containers lists the project's containers in creation order.
func (s *Service) Containers(projectID string) []domain.Container {
	s.mu.Lock()
	defer s.mu.Unlock()

	var listed []*domain.Container
	for _, container := range s.containers {
		if container.ProjectID == projectID {
			listed = append(listed, container)
		}
	}
	return cloneAll(listed)
}

// DeleteContainer deletes a container of the project and keeps its secrets.
func (s *Service) DeleteContainer(projectID, id string) error {
	return s.changeContainer(id, func(container *domain.Container) error {
		if container.ProjectID != projectID {
			return ErrContainerNotFound
		}
		s.leftovers.ofContainers = leaveConsumers(s.leftovers.ofContainers, container.Consumers,
			func(consumer domain.ContainerConsumer) string { return consumer.ProjectID })
		s.containers = slices.DeleteFunc(s.containers, func(other *domain.Container) bool { return other == container })
		return nil
	})
}

func (s *Service) AddContainerSecret(projectID, id string, reference domain.SecretReference) error {
	return s.changeContainer(id, func(container *domain.Container) error {
		if !s.hasProjectSecret(projectID, reference.SecretID) {
			return ErrSecretNotFound
		}
		if slices.ContainsFunc(container.Secrets, reference.Matches) {
			return ErrContainerSecretExists
		}
		container.Secrets = append(container.Secrets, reference)
		return nil
	})
}

func (s *Service) RemoveContainerSecret(projectID, id string, reference domain.SecretReference) error {
	return s.changeContainer(id, func(container *domain.Container) error {
		if !s.hasProjectSecret(projectID, reference.SecretID) {
			return ErrSecretNotFound
		}
		if !slices.ContainsFunc(container.Secrets, reference.Matches) {
			return ErrContainerSecretNotFound
		}
		container.Secrets = slices.DeleteFunc(container.Secrets, reference.Matches)
		return nil
	})
}

// SetContainerACL replaces the ACL, or merges the change into it.
func (s *Service) SetContainerACL(id string, change domain.ACLChange, replace bool) error {
	return s.changeContainer(id, func(container *domain.Container) error {
		now := s.timestamp()
		container.ACL, container.UpdatedAt = applyACL(container.ACL, change, replace, now), now
		return nil
	})
}

func (s *Service) DeleteContainerACL(id string) error {
	return s.changeContainer(id, func(container *domain.Container) error {
		container.ACL = nil
		return nil
	})
}

// AddContainerConsumer registers a consumer once, however often it is added.
// Consumers are kept in name order.
func (s *Service) AddContainerConsumer(id string, consumer domain.ContainerConsumer) (domain.Container, error) {
	var changed domain.Container
	err := s.changeContainer(id, func(container *domain.Container) error {
		if containerConsumerIndex(container, consumer) < 0 {
			consumer.ID = s.newID()
			consumer.CreatedAt = s.timestamp()
			consumer.UpdatedAt = consumer.CreatedAt
			container.Consumers = append(container.Consumers, consumer)
			slices.SortStableFunc(container.Consumers, func(a, b domain.ContainerConsumer) int {
				return strings.Compare(a.Name, b.Name)
			})
			container.UpdatedAt = consumer.CreatedAt
		}
		changed = container.Clone()
		return nil
	})
	return changed, err
}

// RemoveContainerConsumer lets the project that registered the consumer or owns
// the container remove it. The project is taken from consumer.
func (s *Service) RemoveContainerConsumer(id string, consumer domain.ContainerConsumer) (domain.Container, error) {
	var changed domain.Container
	err := s.changeContainer(id, func(container *domain.Container) error {
		index := containerConsumerIndex(container, consumer)
		if index < 0 {
			return ErrConsumerNotFound
		}
		if container.Consumers[index].ProjectID != consumer.ProjectID && container.ProjectID != consumer.ProjectID {
			return ErrConsumerOwnershipMismatch
		}
		container.Consumers = slices.Delete(container.Consumers, index, index+1)
		changed = container.Clone()
		return nil
	})
	return changed, err
}

func containerConsumerIndex(container *domain.Container, consumer domain.ContainerConsumer) int {
	return slices.IndexFunc(container.Consumers, func(other domain.ContainerConsumer) bool {
		return other.Name == consumer.Name && other.URL == consumer.URL
	})
}

func (s *Service) changeContainer(id string, change func(*domain.Container) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	container, err := s.findContainer(id)
	if err != nil {
		return err
	}
	return change(container)
}
