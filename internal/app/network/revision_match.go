package network

import (
	"errors"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrRevisionConstraintFailed = errors.New("revision constraint failed")
	ErrRevisionUnsupported      = errors.New("revision matching unsupported")
)

type RevisionConstraintError struct {
	Expected string
	Current  int
}

func (e *RevisionConstraintError) Error() string {
	return "Constrained to " + e.Expected + ", but current revision is " + strconv.Itoa(e.Current)
}

func (e *RevisionConstraintError) Unwrap() error { return ErrRevisionConstraintFailed }

// RevisionMatch is one request's If-Match constraint. A write checks it under
// the service lock and records the failure for the caller to report.
type RevisionMatch struct {
	expected string
	failure  *RevisionConstraintError
	refused  bool
}

// NewRevisionMatch takes a canonical, unbounded decimal integer. Comparing its
// text avoids adding an artificial machine-integer bound to client revisions.
func NewRevisionMatch(expected string) *RevisionMatch {
	return &RevisionMatch{expected: expected}
}

func (m *RevisionMatch) Failure() *RevisionConstraintError {
	if m == nil {
		return nil
	}
	return m.failure
}

func (m *RevisionMatch) Refused() bool {
	return m != nil && m.refused
}

// refuseRevision rejects a constrained write of a resource without revisions.
// It runs where checkRevision would, and only when the write changes a record.
func refuseRevision(matches []*RevisionMatch) error {
	for _, match := range matches {
		if match != nil {
			match.refused = true
			return ErrRevisionUnsupported
		}
	}
	return nil
}

// checkRevision runs after every refusal of a write and before its first change.
func checkRevision(matches []*RevisionMatch, attributes domain.StandardAttributes) error {
	for _, match := range matches {
		if match != nil && match.expected != strconv.Itoa(attributes.RevisionNumber) {
			match.failure = &RevisionConstraintError{Expected: match.expected, Current: attributes.RevisionNumber}
			return match.failure
		}
	}
	return nil
}
