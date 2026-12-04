package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (r *Resources) AddAssignment(assignment domain.Assignment) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if slices.Contains(r.assignments, assignment) {
		return false
	}
	r.assignments = append(r.assignments, assignment)
	return true
}

func (r *Resources) HasAssignment(assignment domain.Assignment) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Contains(r.assignments, assignment)
}

func (r *Resources) RemoveAssignment(assignment domain.Assignment) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.assignments)
	r.assignments = slices.DeleteFunc(r.assignments, func(a domain.Assignment) bool { return a == assignment })
	return len(r.assignments) != before
}
