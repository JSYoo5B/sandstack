package compute

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

var (
	ErrMigrationMarkerNotFound = errors.New("compute migration marker not found")
	ErrMigrationNotFound       = errors.New("compute migration not found")
)

// MigrationFilter selects migration records. A nil field does not filter.
// Sorted lists newest first and pages by UUID marker; otherwise records are
// listed in creation order.
type MigrationFilter struct {
	Status        *string
	Host          *string
	SourceCompute *string
	Node          *string
	Type          *string
	ServerID      *string
	UUID          *string
	UserID        *string
	ProjectID     *string
	Since         *time.Time
	Before        *time.Time
	Sorted        bool
	Limit         *int
	Marker        *string
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/migrate.py#L158-L166
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L443-L446
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6650
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/migration.py#L195-L200
func (s *Service) recordResizeMigration(
	request ActionRequest, server domain.Server, oldFlavor domain.InstanceFlavor, uuid string,
) {
	now := s.now().UTC()
	s.nextMigrationID++
	s.migrations = append(s.migrations, domain.Migration{
		ID:                  s.nextMigrationID,
		UUID:                uuid,
		ServerID:            server.ID,
		Type:                domain.MigrationTypeResize,
		Status:              domain.MigrationStatusFinished,
		SourceCompute:       ComputeHost,
		SourceNode:          ComputeHost,
		DestCompute:         ComputeHost,
		DestNode:            ComputeHost,
		DestHost:            hostIP,
		OldFlavorInternalID: oldFlavor.InternalID,
		NewFlavorInternalID: server.Flavor.InternalID,
		UserID:              request.UserID,
		ProjectID:           request.actorProject(),
		CreatedAt:           now,
		UpdatedAt:           &now,
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L656
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L5628
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2658-L2700
func (s *Service) closeResizeMigration(serverID, status string) {
	for i := len(s.migrations) - 1; i >= 0; i-- {
		migration := &s.migrations[i]
		if migration.ServerID == serverID && migration.Status == domain.MigrationStatusFinished {
			now := s.now().UTC()
			migration.Status = status
			migration.UpdatedAt = &now
			return
		}
	}
}

func (s *Service) unfinishedMigration() bool {
	return slices.ContainsFunc(s.migrations, func(migration domain.Migration) bool {
		return migration.Status == domain.MigrationStatusFinished
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1345-L1365
func (s *Service) removeMigrations(serverID string) {
	s.migrations = slices.DeleteFunc(s.migrations, func(migration domain.Migration) bool {
		return migration.ServerID == serverID
	})
}

// ListMigrations returns the migration records that match the filter.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3363-L3434
func (s *Service) ListMigrations(filter MigrationFilter) ([]domain.Migration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if filter.Limit != nil && *filter.Limit == 0 {
		return []domain.Migration{}, nil
	}
	migrations := []domain.Migration{}
	for _, migration := range s.migrations {
		if filter.matches(migration) {
			migrations = append(migrations, cloneMigration(migration))
		}
	}
	if !filter.Sorted {
		return migrations, nil
	}
	slices.SortFunc(migrations, compareNewestMigration)
	if filter.Marker != nil {
		index := slices.IndexFunc(s.migrations, func(migration domain.Migration) bool {
			return migration.UUID == *filter.Marker
		})
		if index < 0 {
			return nil, ErrMigrationMarkerNotFound
		}
		marker := s.migrations[index]
		migrations = slices.DeleteFunc(migrations, func(migration domain.Migration) bool {
			return compareNewestMigration(migration, marker) <= 0
		})
	}
	if filter.Limit != nil && len(migrations) > *filter.Limit {
		migrations = migrations[:*filter.Limit]
	}
	return migrations, nil
}

// FindServerMigration returns the server's migration with the integer ID.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L150-L191
func (s *Service) FindServerMigration(serverID, id string) (domain.Migration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	canonical, valid := integers.Parse(id)
	for _, migration := range s.migrations {
		if valid && migration.ServerID == serverID && canonical == strconv.Itoa(migration.ID) {
			return cloneMigration(migration), nil
		}
	}
	return domain.Migration{}, ErrMigrationNotFound
}

func (f MigrationFilter) matches(migration domain.Migration) bool {
	equal := func(want *string, value string) bool { return want == nil || *want == value }
	if f.Host != nil && migration.SourceCompute != *f.Host && migration.DestCompute != *f.Host {
		return false
	}
	if f.Host == nil && !equal(f.SourceCompute, migration.SourceCompute) {
		return false
	}
	if f.Node != nil && migration.SourceNode != *f.Node && migration.DestNode != *f.Node {
		return false
	}
	if f.Since != nil && (migration.UpdatedAt == nil || stored(*migration.UpdatedAt).Before(*f.Since)) {
		return false
	}
	if f.Before != nil && (migration.UpdatedAt == nil || stored(*migration.UpdatedAt).After(*f.Before)) {
		return false
	}
	return equal(f.Status, migration.Status) && equal(f.Type, migration.Type) &&
		equal(f.ServerID, migration.ServerID) && equal(f.UUID, migration.UUID) &&
		equal(f.UserID, migration.UserID) && equal(f.ProjectID, migration.ProjectID)
}

func compareNewestMigration(a, b domain.Migration) int {
	return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
}

func cloneMigration(migration domain.Migration) domain.Migration {
	if migration.UpdatedAt != nil {
		updated := *migration.UpdatedAt
		migration.UpdatedAt = &updated
	}
	return migration
}
