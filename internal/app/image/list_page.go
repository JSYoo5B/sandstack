package image

import (
	"cmp"
	"math/big"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type ListFilter struct {
	IDs              map[string]struct{}
	ContainerFormats map[string]struct{}
	DiskFormats      map[string]struct{}
	Names            map[string]struct{}
	Owner            *string
	UpdatedAt        *DateFilter
	CreatedAt        *DateFilter
	Protected        *bool
	SizeMin          *big.Int
	SizeMax          *big.Int
	Statuses         map[string]struct{}
	Tags             []string
	Properties       map[string]string
	Visibility       *string
	MemberStatus     string
	Hidden           bool
	MinDiskGiB       *int
	MinRAMMiB        *int
}

func (f ListFilter) matches(image domain.Image) bool {
	if f.CreatedAt != nil && !f.CreatedAt.matches(image.CreatedAt) {
		return false
	}
	if f.UpdatedAt != nil && !f.UpdatedAt.matches(image.UpdatedAt) {
		return false
	}
	if f.IDs != nil {
		if _, match := f.IDs[image.ID]; !match {
			return false
		}
	}
	if f.ContainerFormats != nil {
		if _, match := f.ContainerFormats[image.ContainerFormat]; image.ContainerFormat == "" || !match {
			return false
		}
	}
	if f.DiskFormats != nil {
		if _, match := f.DiskFormats[image.DiskFormat]; image.DiskFormat == "" || !match {
			return false
		}
	}
	if (f.MinDiskGiB != nil && *f.MinDiskGiB != image.MinDiskGiB) ||
		(f.MinRAMMiB != nil && *f.MinRAMMiB != image.MinRAMMiB) {
		return false
	}
	if f.Hidden != image.Hidden {
		return false
	}
	if f.Names != nil {
		if _, match := f.Names[image.Name]; !match {
			return false
		}
	}
	if f.Statuses != nil {
		if _, match := f.Statuses[image.Status()]; !match {
			return false
		}
	}
	if f.Owner != nil && *f.Owner != image.ProjectID {
		return false
	}
	if f.Protected != nil && *f.Protected != image.Protected {
		return false
	}
	if f.SizeMin != nil || f.SizeMax != nil {
		if !image.HasKnownSize() {
			return false
		}
		size := big.NewInt(image.Size)
		if (f.SizeMin != nil && size.Cmp(f.SizeMin) < 0) ||
			(f.SizeMax != nil && size.Cmp(f.SizeMax) > 0) {
			return false
		}
	}
	for _, tag := range f.Tags {
		if _, found := slices.BinarySearch(image.Tags, tag); !found {
			return false
		}
	}
	for key, value := range f.Properties {
		stored, exists := image.Properties[key]
		if !exists || stored != value {
			return false
		}
	}
	return true
}

type ImagePage struct {
	Images     []domain.Image
	NextMarker string
}

type SortOrder uint8

const (
	SortCreatedAtDescending SortOrder = iota
	SortCreatedAtAscending
	SortNameAscending
	SortNameDescending
)

type PageOptions struct {
	Filter ListFilter
	Marker *string
	Limit  int
	Sort   SortOrder
}

func (s *Service) List(projectID string, filter ListFilter) []domain.Image {
	page, _ := s.ListPage(projectID, PageOptions{Filter: filter, Limit: -1})
	return page.Images
}

// ListPage resolves marker visibility before applying filters or limiting results.
func (s *Service) ListPage(projectID string, options PageOptions) (ImagePage, error) {
	return s.listPage(viewer{projectID: projectID}, options)
}

func (s *Service) listPage(v viewer, options PageOptions) (ImagePage, error) {
	s.mu.RLock()
	page := ImagePage{Images: []domain.Image{}}
	anchor, err := s.listMarker(v, options.Marker)
	if err != nil {
		s.mu.RUnlock()
		return ImagePage{}, err
	}
	if options.Limit == 0 {
		s.mu.RUnlock()
		return page, nil
	}
	for _, image := range s.images {
		if (options.Marker == nil || compareImages(image, anchor, options.Sort) > 0) &&
			s.listed(v, image, options.Filter) {
			page.Images = append(page.Images, image)
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(page.Images, func(a, b domain.Image) int { return compareImages(a, b, options.Sort) })
	if options.Limit > 0 && len(page.Images) >= options.Limit {
		page.Images = page.Images[:options.Limit:options.Limit]
		page.NextMarker = page.Images[options.Limit-1].ID
	}
	for i, image := range page.Images {
		page.Images[i] = snapshot(image)
	}
	return page, nil
}

// listMarker checks marker visibility with the service lock held.
func (s *Service) listMarker(v viewer, marker *string) (domain.Image, error) {
	if marker == nil {
		return domain.Image{}, nil
	}
	anchor, found := s.images[*marker]
	if !found || *marker == "" {
		return domain.Image{}, ErrImageNotFound
	}
	if !s.visible(v, anchor) {
		return domain.Image{}, ErrImageMarkerForbidden
	}
	return anchor, nil
}

func compareImages(a, b domain.Image, order SortOrder) int {
	if order == SortNameAscending || order == SortNameDescending {
		if nameOrder := cmp.Compare(a.Name, b.Name); nameOrder != 0 {
			if order == SortNameDescending {
				return -nameOrder
			}
			return nameOrder
		}
	}
	if order == SortCreatedAtAscending || order == SortNameAscending {
		if dateOrder := a.CreatedAt.Compare(b.CreatedAt); dateOrder != 0 {
			return dateOrder
		}
		return cmp.Compare(a.ID, b.ID)
	}
	if dateOrder := b.CreatedAt.Compare(a.CreatedAt); dateOrder != 0 {
		return dateOrder
	}
	return cmp.Compare(b.ID, a.ID)
}
