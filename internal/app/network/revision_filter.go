package network

import (
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// RevisionFilter keeps resources at any of the listed canonical revision numbers.
type RevisionFilter []string

func (f RevisionFilter) matches(attributes domain.StandardAttributes) bool {
	return len(f) == 0 || slices.Contains(f, strconv.Itoa(attributes.RevisionNumber))
}
