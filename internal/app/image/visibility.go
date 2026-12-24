package image

import (
	"errors"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	VisibilityAll   = "all"
	MemberStatusAll = "all"
)

var (
	ErrImageForbidden  = errors.New("image is not owned by the project")
	ErrImagePublicize  = errors.New("only an administrator can make an image public")
	ErrImageVisibility = errors.New("image visibility must be community, public, private, or shared")
)

func checkVisibility(visibility string) error {
	switch visibility {
	case domain.VisibilityCommunity, domain.VisibilityShared, domain.VisibilityPrivate, domain.VisibilityPublic:
		return nil
	default:
		return ErrImageVisibility
	}
}

type viewer struct {
	projectID string
	admin     bool
}

// visible runs with the lock held.
func (s *Service) visible(v viewer, image domain.Image) bool {
	projectID := v.projectID
	switch {
	case v.admin, image.ProjectID == "", projectID == image.ProjectID:
		return true
	case image.Visibility == domain.VisibilityPublic, image.Visibility == domain.VisibilityCommunity:
		return true
	case image.Visibility == domain.VisibilityShared:
		_, member := s.members[image.ID][projectID]
		return member
	default:
		return false
	}
}

// visibleImage runs with the lock held.
func (s *Service) visibleImage(projectID, imageID string) (domain.Image, error) {
	return s.viewableImage(viewer{projectID: projectID}, imageID)
}

func (s *Service) viewableImage(v viewer, imageID string) (domain.Image, error) {
	image, ok := s.images[imageID]
	if !ok || !s.visible(v, image) {
		return domain.Image{}, ErrImageNotFound
	}
	return image, nil
}

func (s *Service) authorizedImage(a access, action, imageID string) (domain.Image, error) {
	image, err := s.viewableImage(a.viewer(), imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if err := a.enforceImage(action, image); err != nil {
		return domain.Image{}, err
	}
	return image, nil
}

// ownedImage runs with the lock held.
func (s *Service) ownedImage(projectID, imageID string) (domain.Image, error) {
	image, err := s.visibleImage(projectID, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	if projectID != image.ProjectID {
		return domain.Image{}, ErrImageForbidden
	}
	return image, nil
}

// listed runs with the lock held.
func (s *Service) listed(v viewer, image domain.Image, filter ListFilter) bool {
	projectID := v.projectID
	owned := projectID == image.ProjectID
	switch image.Visibility {
	case domain.VisibilityPublic, domain.VisibilityCommunity:
	case domain.VisibilityShared:
		if !v.admin && !owned && !s.memberStatusMatches(projectID, image.ID, filter.MemberStatus) {
			return false
		}
	default:
		if !v.admin && !owned {
			return false
		}
	}
	switch {
	case filter.Visibility != nil:
		if *filter.Visibility != VisibilityAll && *filter.Visibility != image.Visibility {
			return false
		}
	case image.Visibility == domain.VisibilityCommunity && !owned:
		return false
	}
	return filter.matches(image)
}

// memberStatusMatches runs with the lock held.
func (s *Service) memberStatusMatches(projectID, imageID, status string) bool {
	member, ok := s.members[imageID][projectID]
	if !ok {
		return false
	}
	if status == "" {
		status = domain.MemberAccepted
	}
	return status == MemberStatusAll || status == member.Status
}

func (s *Service) AdminGet(imageID string) (domain.Image, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.viewableImage(viewer{admin: true}, imageID)
	if err != nil {
		return domain.Image{}, err
	}
	return snapshot(image), nil
}

// HasActiveTag reports whether the list of an administrator in the project
// holds an active image with the tag.
func (s *Service) HasActiveTag(projectID, tag string) bool {
	page, err := s.listPage(viewer{projectID: projectID, admin: true}, PageOptions{
		Filter: ListFilter{Tags: []string{tag}, Statuses: map[string]struct{}{"active": {}}}, Limit: 1,
	})
	return err == nil && len(page.Images) > 0
}

// IDsByName returns the IDs of the listed images with the exact name.
func (s *Service) IDsByName(projectID string, admin bool, name string) []string {
	page, err := s.listPage(viewer{projectID: projectID, admin: admin}, PageOptions{
		Filter: ListFilter{Names: map[string]struct{}{name: {}}}, Limit: -1,
	})
	if err != nil {
		return nil
	}
	ids := make([]string, len(page.Images))
	for i, image := range page.Images {
		ids[i] = image.ID
	}
	return ids
}
