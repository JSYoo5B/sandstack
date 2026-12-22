package network

type FloatingIPFailureKind int

const (
	FloatingIPFailed FloatingIPFailureKind = iota
	FloatingIPBadRequest
	FloatingIPConflict
	FloatingIPExhausted
	FloatingIPOverQuota
)

type FloatingIPFailure struct {
	Kind    FloatingIPFailureKind
	Message string
}

func (e *FloatingIPFailure) Error() string { return e.Message }
