package volume

import (
	"cmp"
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrUnsupportedTransferSortKey = errors.New("the transfer list cannot sort by salt or crypt_hash")

var transferSortColumns = []string{
	"id", "volume_id", "display_name", "salt", "crypt_hash", "expires_at", "no_snapshots",
	"source_project_id", "destination_project_id", "accepted",
	"created_at", "updated_at", "deleted_at", "deleted",
}

type TransferListOptions struct {
	AllProjects  bool
	Admin        bool
	Project      string
	Filters      map[string]string
	MatchNothing bool
	SortKeys     []string
	SortDirs     []string
	Marker       *string
	Limit        *int
	Offset       int
}

func (s *Service) ListTransferPage(projectID string, options TransferListOptions) ([]domain.Transfer, error) {
	keys, dirs, err := cinderSortOrder(options.SortKeys, options.SortDirs)
	if err != nil {
		return nil, err
	}
	if options.MatchNothing {
		return []domain.Transfer{}, nil
	}
	transfers := slices.DeleteFunc(s.listTransfers(projectID, options.AllProjects), func(transfer domain.Transfer) bool {
		return !transferMatches(transfer, options.Filters) ||
			options.AllProjects && options.Project != "" && transfer.ProjectID != options.Project
	})
	var marker domain.Transfer
	if options.Marker != nil {
		markerProject := projectID
		if owner, ok := s.TransferProject(*options.Marker); ok && options.Admin {
			markerProject = owner
		}
		if marker, err = s.GetTransfer(markerProject, *options.Marker); err != nil {
			return nil, err
		}
	}
	for _, key := range keys {
		if !slices.Contains(transferSortColumns, key) {
			return nil, ErrInvalidSortKey
		}
		if key == "salt" || key == "crypt_hash" {
			return nil, ErrUnsupportedTransferSortKey
		}
	}
	order := func(a, b domain.Transfer) int {
		for i, key := range keys {
			result := compareTransferColumn(a, b, key)
			if dirs[i] == "desc" {
				result = -result
			}
			if result != 0 {
				return result
			}
		}
		return 0
	}
	slices.SortFunc(transfers, order)
	if options.Marker != nil {
		transfers = slices.DeleteFunc(transfers, func(transfer domain.Transfer) bool {
			return order(transfer, marker) <= 0
		})
	}
	transfers = transfers[min(options.Offset, len(transfers)):]
	if options.Limit != nil {
		transfers = transfers[:min(*options.Limit, len(transfers))]
	}
	return transfers, nil
}

func transferMatches(transfer domain.Transfer, filters map[string]string) bool {
	for key, value := range filters {
		var field string
		switch key {
		case "id":
			field = transfer.ID
		case "volume_id":
			field = transfer.VolumeID
		case "display_name":
			if !transfer.Name.Valid {
				return false
			}
			field = transfer.Name.Value
		case "source_project_id":
			field = transfer.ProjectID
		case "destination_project_id", "expires_at", "updated_at", "deleted_at":
			// These columns are null until the transfer is accepted and leaves the list.
			return false
		}
		if field != value {
			return false
		}
	}
	return true
}

func compareTransferColumn(a, b domain.Transfer, key string) int {
	switch key {
	case "id":
		return cmp.Compare(a.ID, b.ID)
	case "volume_id":
		return cmp.Compare(a.VolumeID, b.VolumeID)
	case "display_name":
		return cmp.Compare(a.Name.Value, b.Name.Value)
	case "source_project_id":
		return cmp.Compare(a.ProjectID, b.ProjectID)
	case "created_at":
		return a.CreatedAt.Compare(b.CreatedAt)
	case "no_snapshots":
		return compareBool(a.NoSnapshots, b.NoSnapshots)
	}
	return 0
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
