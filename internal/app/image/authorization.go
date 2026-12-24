package image

import (
	"errors"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

var ErrImageConcealed = errors.New("image policy hides the image from the caller")

var enforcer = newEnforcer()

func newEnforcer() *policy.Enforcer {
	enforcer, err := policy.NewEnforcer(policyRules)
	if err != nil {
		panic(err)
	}
	return enforcer
}

type Caller struct {
	UserID          string
	UserDomainID    string
	ProjectID       string
	ProjectDomainID string
	DomainID        string
	System          bool
	Roles           []string
}

type ForbiddenError struct {
	Action string
}

func (e *ForbiddenError) Error() string {
	return "You are not authorized to complete " + e.Action + " action."
}

func (e *ForbiddenError) Is(target error) bool {
	switch e.Action {
	case "publicize_image":
		return target == ErrImagePublicize
	case "add_member", "delete_member", "get_member", "get_members", "modify_member":
		return target == ErrMemberForbidden
	}
	return target == ErrImageForbidden
}

type access struct {
	projectID   string
	credentials map[string]any
	admin       bool
}

func authorize(caller Caller) access {
	scoped := policy.Credentials{
		UserID:          caller.UserID,
		UserDomainID:    caller.UserDomainID,
		ProjectID:       caller.ProjectID,
		ProjectDomainID: caller.ProjectDomainID,
		DomainID:        caller.DomainID,
		Roles:           caller.Roles,
	}
	if caller.System {
		scoped.SystemScope = "all"
	}
	credentials := scoped.Values()
	return access{
		projectID:   caller.ProjectID,
		credentials: credentials,
		admin:       enforcer.Allowed("context_is_admin", policy.Target{}, credentials),
	}
}

func (a access) viewer() viewer {
	return viewer{projectID: a.projectID, admin: a.admin}
}

func (a access) allowed(action string, target policy.Target) bool {
	return enforcer.Allowed(action, target, a.credentials)
}

func (a access) enforce(action string, target policy.Target) error {
	if !a.allowed(action, target) {
		return &ForbiddenError{Action: action}
	}
	return nil
}

func (a access) enforceImage(action string, image domain.Image) error {
	target := a.imageTarget(image)
	if a.allowed(action, target) {
		return nil
	}
	if action == "get_image" || !a.allowed("get_image", target) {
		return ErrImageConcealed
	}
	return &ForbiddenError{Action: action}
}

func (a access) enforceMember(action string, image domain.Image) error {
	if err := a.enforceImage("get_image", image); err != nil {
		return err
	}
	return a.enforce(action, a.imageTarget(image))
}

func (a access) enforceVisibility(visibility string, target policy.Target) error {
	switch visibility {
	case domain.VisibilityPublic:
		return a.enforce("publicize_image", target)
	case domain.VisibilityCommunity:
		return a.enforce("communitize_image", target)
	}
	return nil
}

func (a access) imageTarget(image domain.Image) policy.Target {
	var member any
	if image.Visibility == domain.VisibilityShared && a.projectID != image.ProjectID {
		member = a.projectID
	}
	owner := optionalValue(image.ProjectID)
	return policy.Target{
		"id":         image.ID,
		"project_id": owner,
		"owner":      owner,
		"visibility": image.Visibility,
		"member_id":  member,
	}
}

func (a access) createTarget(visibility string, owner *Owner) policy.Target {
	if visibility == "" {
		visibility = domain.VisibilityPrivate
	}
	var ownerValue any = a.projectID
	if owner != nil {
		ownerValue = owner.targetValue()
	}
	return policy.Target{
		"project_id": ownerValue,
		"owner":      ownerValue,
		"visibility": visibility,
	}
}

func optionalValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Service) CheckImportInfoDetail(caller Caller) error {
	access := authorize(caller)
	return access.enforce("import_info_detail", policy.Target{})
}
