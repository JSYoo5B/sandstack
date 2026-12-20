package image

const fileStoreLocationPrefix = "file:///var/lib/glance/images/"

type Location struct {
	URL      string
	Metadata map[string]any
}

func (s *Service) FetchLocations(caller Caller, imageID string) ([]Location, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	image, err := s.authorizedImage(access, "fetch_image_location", imageID)
	if err != nil {
		return nil, err
	}
	switch image.Status() {
	case "active", "deactivated":
		return []Location{{URL: fileStoreLocationPrefix + image.ID, Metadata: map[string]any{}}}, nil
	}
	return []Location{}, nil
}
