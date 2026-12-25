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
	Statuses         map[string]struct{}
	Tags             []string
	Properties       map[string]string
	Checksum         *string
	HashAlgo         *string
	HashValue        *string
	Numeric          []NumericFilter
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
		if _, match := f.Names[image.Name]; !match || image.NameNull {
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
	if !matchesStored(f.Checksum, image.Checksum) || !matchesStored(f.HashAlgo, image.HashAlgo) ||
		!matchesStored(f.HashValue, image.HashValue) {
		return false
	}
	for _, filter := range f.Numeric {
		if !filter.matches(image) {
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

// NumericAttribute names an integer image column that list filters compare.
type NumericAttribute uint8

const (
	AttributeSize NumericAttribute = iota
	AttributeVirtualSize
	AttributeMinDisk
	AttributeMinRAM
)

// NumericFilter bounds an attribute inclusively; a nil bound is open.
type NumericFilter struct {
	Attribute NumericAttribute
	Min       *big.Int
	Max       *big.Int
}

func (f NumericFilter) matches(image domain.Image) bool {
	var stored int64
	switch f.Attribute {
	case AttributeSize:
		if !image.HasKnownSize() {
			return false
		}
		stored = image.Size
	case AttributeVirtualSize:
		if image.VirtualSize == 0 {
			return false
		}
		stored = image.VirtualSize
	case AttributeMinDisk:
		stored = int64(image.MinDiskGiB)
	case AttributeMinRAM:
		stored = int64(image.MinRAMMiB)
	}
	value := big.NewInt(stored)
	return (f.Min == nil || value.Cmp(f.Min) >= 0) && (f.Max == nil || value.Cmp(f.Max) <= 0)
}

func matchesStored(filter *string, stored string) bool {
	return filter == nil || (stored != "" && stored == *filter)
}

type SortField uint8

const (
	SortByCreatedAt SortField = iota
	SortByUpdatedAt
	SortByName
	SortByStatus
	SortByContainerFormat
	SortByDiskFormat
	SortBySize
	SortByID
)

type SortKey struct {
	Field      SortField
	Descending bool
}

// SortOrder lists keys by precedence. It must end in a unique key; nil selects
// SortCreatedAtDescending.
type SortOrder []SortKey

var (
	SortCreatedAtDescending = SortOrder{{SortByCreatedAt, true}, {SortByID, true}}
	SortCreatedAtAscending  = SortOrder{{Field: SortByCreatedAt}, {Field: SortByID}}
	SortNameAscending       = SortOrder{{Field: SortByName}, {Field: SortByCreatedAt}, {Field: SortByID}}
	SortNameDescending      = SortOrder{{SortByName, true}, {SortByCreatedAt, true}, {SortByID, true}}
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

// listMarker checks marker visibility with the service lock held. Glance keeps
// the rows of deleted images and shows them to an administrator here.
//
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L283-L310
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/context.py#L87-L90
func (s *Service) listMarker(v viewer, marker *string) (domain.Image, error) {
	if marker == nil {
		return domain.Image{}, nil
	}
	anchor, found := s.images[*marker]
	if !found && v.admin {
		anchor, found = s.deleted[*marker]
	}
	if !found || *marker == "" {
		return domain.Image{}, ErrImageNotFound
	}
	if !s.visible(v, anchor) {
		return domain.Image{}, ErrImageMarkerForbidden
	}
	return anchor, nil
}

func compareImages(a, b domain.Image, order SortOrder) int {
	if len(order) == 0 {
		order = SortCreatedAtDescending
	}
	for _, key := range order {
		if result := compareImageField(a, b, key.Field); result != 0 {
			if key.Descending {
				return -result
			}
			return result
		}
	}
	return 0
}

// compareImageField orders absent formats and sizes before any stored value.
func compareImageField(a, b domain.Image, field SortField) int {
	switch field {
	case SortByUpdatedAt:
		return a.UpdatedAt.Compare(b.UpdatedAt)
	case SortByName:
		if a.NameNull != b.NameNull {
			if a.NameNull {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	case SortByStatus:
		return cmp.Compare(a.Status(), b.Status())
	case SortByContainerFormat:
		return cmp.Compare(a.ContainerFormat, b.ContainerFormat)
	case SortByDiskFormat:
		return cmp.Compare(a.DiskFormat, b.DiskFormat)
	case SortBySize:
		return cmp.Compare(sortSize(a), sortSize(b))
	case SortByID:
		return cmp.Compare(a.ID, b.ID)
	default:
		return a.CreatedAt.Compare(b.CreatedAt)
	}
}

func sortSize(image domain.Image) int64 {
	if !image.HasKnownSize() {
		return -1
	}
	return image.Size
}
