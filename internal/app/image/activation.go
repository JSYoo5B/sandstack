package image

import "fmt"

type ActivationStatusError struct {
	Action string
	Status string
}

func (e *ActivationStatusError) Error() string {
	return fmt.Sprintf("Not allowed to %s image in status '%s'", e.Action, e.Status)
}

func (s *Service) Deactivate(projectID, imageID string) error {
	return s.setActivation(projectID, imageID, "deactivate", true)
}

func (s *Service) Reactivate(projectID, imageID string) error {
	return s.setActivation(projectID, imageID, "reactivate", false)
}

func (s *Service) setActivation(projectID, imageID, action string, deactivated bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	image, err := s.ownedImage(projectID, imageID)
	if err != nil {
		return err
	}
	switch status := image.Status(); status {
	case "active", "deactivated":
	default:
		return &ActivationStatusError{Action: action, Status: status}
	}
	if image.Deactivated == deactivated {
		return nil
	}
	image.Deactivated = deactivated
	image.UpdatedAt = s.now().UTC()
	s.images[imageID] = image
	return nil
}
