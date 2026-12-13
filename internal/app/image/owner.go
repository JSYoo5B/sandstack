package image

import (
	"errors"
	"fmt"
)

var ErrOwnerUpdateForbidden = errors.New("Owner can't be updated by non admin.")

type Owner struct {
	ProjectID string
	Null      bool
}

func (o Owner) projectID() string {
	if o.Null {
		return ""
	}
	return o.ProjectID
}

func (o Owner) targetValue() any {
	if o.Null {
		return nil
	}
	return o.ProjectID
}

type OwnerCreateForbiddenError struct {
	Owner Owner
}

func (e *OwnerCreateForbiddenError) Error() string {
	owner := e.Owner.ProjectID
	if e.Owner.Null {
		owner = "None"
	}
	return fmt.Sprintf("You are not permitted to create images owned by '%s'", owner)
}
