package compute

import (
	"cmp"
	"errors"
	"maps"
	"regexp"
	"slices"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var ErrServerMarkerNotFound = errors.New("compute server list marker not found")

type PageOptions struct {
	Filter ListFilter
	Marker string
	Limit  int
	Sort   []SortKey
}

type ServerPage struct {
	Servers    []ServerDetail
	NextMarker string
}

type ServerSummaryPage struct {
	Servers    []ServerSummary
	NextMarker string
}

// DeletedScope selects live servers, deleted servers, or both.
type DeletedScope int

const (
	LiveServers DeletedScope = iota
	DeletedServers
	LiveAndDeletedServers
)

type ListFilter struct {
	Deleted       DeletedScope
	SoftDeleted   *bool
	AllProjects   bool
	CandidateIDs  map[string]struct{}
	Status        *domain.Status
	OrStatuses    []domain.Status
	Locked        *bool
	Name          *regexp.Regexp
	ID            *string
	Image         *string
	Flavor        *string
	ChangesSince  *time.Time
	ChangesBefore *time.Time
	Tags          []string
	TagsAny       []string
	NotTags       []string
	NotTagsAny    []string
	Attributes    AttributeFilter
	ReservationID *regexp.Regexp
}

type ServerSummary struct {
	ID   string
	Name string
}

func (s *Service) ListBasic(projectID string, filter ListFilter) []ServerSummary {
	page, _ := s.ListBasicPage(projectID, PageOptions{Filter: filter, Limit: -1})
	return page.Servers
}

func (s *Service) ListBasicPage(projectID string, options PageOptions) (ServerSummaryPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	records, next, err := s.listPageRecords(projectID, options)
	if err != nil {
		return ServerSummaryPage{}, err
	}
	summaries := make([]ServerSummary, len(records))
	for i, record := range records {
		summaries[i] = ServerSummary{ID: record.server.ID, Name: record.server.Name}
	}
	return ServerSummaryPage{Servers: summaries, NextMarker: next}, nil
}

func (s *Service) List(projectID string, filter ListFilter) []ServerDetail {
	page, _ := s.ListPage(projectID, PageOptions{Filter: filter, Limit: -1})
	return page.Servers
}

func (s *Service) ListPage(projectID string, options PageOptions) (ServerPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	records, next, err := s.listPageRecords(projectID, options)
	if err != nil {
		return ServerPage{}, err
	}
	details := make([]ServerDetail, len(records))
	for i, record := range records {
		details[i] = s.liveDetail(record)
	}
	return ServerPage{Servers: details, NextMarker: next}, nil
}

// listPageRecords selects live records with the compute read lock held. Marker
// lookup is global, while returned records remain bounded by project visibility
// unless the filter selects all projects.
func (s *Service) listPageRecords(projectID string, options PageOptions) ([]*serverRecord, string, error) {
	if options.Filter.CandidateIDs != nil && len(options.Filter.CandidateIDs) == 0 {
		return nil, "", nil
	}
	if options.Filter.Flavor != nil {
		if !s.flavorExists(*options.Filter.Flavor) {
			return nil, "", nil
		}
	}
	var anchor *serverRecord
	if options.Marker != "" {
		anchor = cmp.Or(s.servers[options.Marker], s.deleted[options.Marker])
		if anchor == nil {
			return nil, "", ErrServerMarkerNotFound
		}
	}
	if options.Limit == 0 {
		return nil, "", nil
	}
	sorted := s.listedRecords(options.Filter)
	slices.SortStableFunc(sorted, func(a, b *serverRecord) int { return options.compare(a.server, b.server) })
	records := make([]*serverRecord, 0)
	for _, record := range sorted {
		if (anchor == nil || options.compare(record.server, anchor.server) > 0) &&
			options.Filter.matches(projectID, record.server) {
			records = append(records, record)
		}
	}
	var next string
	if options.Limit > 0 && len(records) >= options.Limit {
		records = records[:options.Limit:options.Limit]
		next = records[options.Limit-1].server.ID
	}
	return records, next, nil
}

// listedRecords counts a soft-deleted server as deleted, unless SoftDeleted
// adds it to the live servers or takes it out of the deleted ones.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1739-L1762
func (s *Service) listedRecords(filter ListFilter) []*serverRecord {
	scope := filter.Deleted
	records := s.sortedRecords()
	if scope != LiveAndDeletedServers {
		softDeleted := scope == DeletedServers
		if filter.SoftDeleted != nil {
			softDeleted = *filter.SoftDeleted
		}
		records = slices.DeleteFunc(records, func(record *serverRecord) bool {
			if record.softDeleted() {
				return !softDeleted
			}
			return scope == DeletedServers
		})
	}
	if scope != LiveServers {
		records = append(records, slices.Collect(maps.Values(s.deleted))...)
		slices.SortFunc(records, func(a, b *serverRecord) int { return compareListedServers(a.server, b.server) })
	}
	return records
}

func (f ListFilter) matches(projectID string, server domain.Server) bool {
	if f.CandidateIDs != nil {
		if _, match := f.CandidateIDs[server.ID]; !match {
			return false
		}
	}
	return (f.AllProjects || server.ProjectID == projectID) &&
		(f.ChangesSince == nil || (!server.UpdatedAt.IsZero() && !stored(server.UpdatedAt).Before(*f.ChangesSince))) &&
		(f.ChangesBefore == nil || (!server.UpdatedAt.IsZero() && !stored(server.UpdatedAt).After(*f.ChangesBefore))) &&
		(f.ID == nil || server.ID == *f.ID) &&
		(f.Image == nil || server.ImageID == *f.Image) &&
		(f.Flavor == nil || server.FlavorID == *f.Flavor) &&
		f.matchesStatus(server) &&
		(f.Locked == nil || server.Locked == *f.Locked) &&
		(f.Name == nil || f.Name.MatchString(server.Name)) &&
		(f.ReservationID == nil || f.ReservationID.MatchString(ReservationID(server))) &&
		f.matchesTags(server.Tags) && f.Attributes.matches(server)
}

// matchesStatus collects the vm_states and the task states of all statuses and
// checks them apart, as Nova does. One status without a task state accepts any.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L128-L144
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L216-L231
func (f ListFilter) matchesStatus(server domain.Server) bool {
	if f.Status == nil {
		return true
	}
	var inState, inTask bool
	for _, status := range append([]domain.Status{*f.Status}, f.OrStatuses...) {
		index := slices.IndexFunc(taskStatuses, func(derived taskStatus) bool { return derived.name == status })
		if index < 0 {
			inState, inTask = inState || server.Status() == status, true
			continue
		}
		derived := taskStatuses[index]
		inState = inState || slices.Contains(derived.states, server.Status())
		inTask = inTask || server.TaskState == derived.task
	}
	return inState && inTask
}

func (f ListFilter) matchesTags(tags []string) bool {
	has := func(tag string) bool { return slices.Contains(tags, tag) }
	return (f.Tags == nil || allMatch(f.Tags, has)) &&
		(f.TagsAny == nil || slices.ContainsFunc(f.TagsAny, has)) &&
		(f.NotTags == nil || !allMatch(f.NotTags, has)) &&
		(f.NotTagsAny == nil || !slices.ContainsFunc(f.NotTagsAny, has))
}

func allMatch(values []string, match func(string) bool) bool {
	for _, value := range values {
		if !match(value) {
			return false
		}
	}
	return true
}

func (s *Service) serverProjects() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var projects []string
	for _, record := range s.sortedRecords() {
		if !slices.Contains(projects, record.server.ProjectID) {
			projects = append(projects, record.server.ProjectID)
		}
	}
	return projects
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/models.py
func stored(moment time.Time) time.Time {
	return moment.Truncate(time.Second)
}
