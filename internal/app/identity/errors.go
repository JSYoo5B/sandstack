package identity

import "errors"

var (
	ErrNotFound   = errors.New("identity resource not found")
	ErrValidation = errors.New("identity request is invalid")
	ErrConflict   = errors.New("identity resource conflicts with an existing one")
	ErrUnexpected = errors.New("identity request failed unexpectedly")
)

type NotFoundError struct {
	Kind string
	ID   string
}

func (e NotFoundError) Error() string {
	return "Could not find " + e.Kind + ": " + e.ID + "."
}

func (e NotFoundError) Is(target error) bool {
	return target == ErrNotFound
}

type ValidationError struct {
	Message string
}

func (e ValidationError) Error() string {
	return e.Message
}

func (e ValidationError) Is(target error) bool {
	return target == ErrValidation
}

type ConflictError struct {
	Kind    string
	Details string
}

func (e ConflictError) Error() string {
	return "Conflict occurred attempting to store " + e.Kind + " - " + e.Details + "."
}

func (e ConflictError) Is(target error) bool {
	return target == ErrConflict
}

type RefusedError struct {
	Message string
}

func (e RefusedError) Error() string {
	return e.Message
}

func (e RefusedError) Is(target error) bool {
	return target == ErrForbidden
}
