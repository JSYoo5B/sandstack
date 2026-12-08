package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrExtraDHCPOptionDuplicate = errors.New("extra DHCP option already exists")
var ErrExtraDHCPOptionNotFound = errors.New("extra DHCP option no longer exists")

type ExtraDHCPOptionNotFoundError struct {
	Name      string
	IPVersion int
}

func (e *ExtraDHCPOptionNotFoundError) Error() string { return ErrExtraDHCPOptionNotFound.Error() }
func (e *ExtraDHCPOptionNotFoundError) Unwrap() error { return ErrExtraDHCPOptionNotFound }

type ExtraDHCPOptionDuplicateError struct {
	Name      string
	IPVersion int
}

func (e *ExtraDHCPOptionDuplicateError) Error() string { return ErrExtraDHCPOptionDuplicate.Error() }
func (e *ExtraDHCPOptionDuplicateError) Unwrap() error { return ErrExtraDHCPOptionDuplicate }

type ExtraDHCPOptionChange struct {
	Name      string
	Value     *string
	IPVersion int
}

type extraDHCPOptionKey struct {
	name      string
	ipVersion int
}

func (change ExtraDHCPOptionChange) key() extraDHCPOptionKey {
	version := change.IPVersion
	if version == 0 {
		version = 4
	}
	return extraDHCPOptionKey{name: change.Name, ipVersion: version}
}

func createExtraDHCPOptions(changes []ExtraDHCPOptionChange) ([]domain.ExtraDHCPOption, error) {
	var options []domain.ExtraDHCPOption
	seen := make(map[extraDHCPOptionKey]struct{}, len(changes))
	for _, change := range changes {
		if change.Value == nil {
			continue
		}
		key := change.key()
		if _, duplicate := seen[key]; duplicate {
			return nil, &ExtraDHCPOptionDuplicateError{Name: key.name, IPVersion: key.ipVersion}
		}
		seen[key] = struct{}{}
		options = append(options, domain.ExtraDHCPOption{
			Name: key.name, Value: *change.Value, IPVersion: key.ipVersion,
		})
	}
	return options, nil
}

// The native updater loads its option objects once before processing the
// request. Newly inserted keys never join that snapshot; deleted objects keep
// their last in-memory value but a later database write cannot find their row.
func updateExtraDHCPOptions(
	existing []domain.ExtraDHCPOption, changes []ExtraDHCPOptionChange,
) ([]domain.ExtraDHCPOption, bool, error) {
	if len(changes) == 0 {
		return existing, false, nil
	}
	type snapshotRow struct {
		value   string
		deleted bool
	}
	snapshot := make(map[extraDHCPOptionKey]snapshotRow, len(existing))
	for _, option := range existing {
		snapshot[extraDHCPOptionKey{name: option.Name, ipVersion: option.IPVersion}] = snapshotRow{value: option.Value}
	}
	options := slices.Clone(existing)
	written := false
	for _, change := range changes {
		key := change.key()
		index := slices.IndexFunc(options, func(option domain.ExtraDHCPOption) bool {
			return option.Name == key.name && option.IPVersion == key.ipVersion
		})
		row, initiallyPresent := snapshot[key]
		if !initiallyPresent {
			if change.Value == nil {
				continue
			}
			if index >= 0 {
				return nil, false, &ExtraDHCPOptionDuplicateError{Name: key.name, IPVersion: key.ipVersion}
			}
			options = append(options, domain.ExtraDHCPOption{
				Name: key.name, Value: *change.Value, IPVersion: key.ipVersion,
			})
			written = true
			continue
		}
		if change.Value != nil && row.value == *change.Value {
			continue
		}
		if row.deleted {
			return nil, false, &ExtraDHCPOptionNotFoundError{Name: key.name, IPVersion: key.ipVersion}
		}
		if change.Value == nil {
			options = slices.Delete(options, index, index+1)
			row.deleted = true
		} else {
			options[index].Value = *change.Value
			row.value = *change.Value
		}
		snapshot[key] = row
		written = true
	}
	return options, written, nil
}
