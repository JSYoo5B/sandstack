package dns

import (
	"errors"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// Caller is the authenticated user together with the context options of the
// request.
type Caller struct {
	Credentials policy.Credentials
	// AllProjects lifts the restriction to the caller's own project.
	AllProjects bool
	// EditManagedRecords allows changes to records Designate manages.
	EditManagedRecords bool
	// DeleteShares lets a deletion take the zone's shares along.
	DeleteShares bool
}

// Options are the context options a request asks for.
type Options struct {
	SudoProjectID      string
	AllProjects        bool
	EditManagedRecords bool
	HardDelete         bool
	DeleteShares       bool
}

// Caller applies the options to the credentials in the order of Designate's
// context middleware. Each option needs its own policy.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/middleware.py
func (s *Service) Caller(credentials policy.Credentials, options Options) (Caller, error) {
	caller := Caller{Credentials: credentials}
	if options.SudoProjectID != "" {
		if err := s.check(caller, "use_sudo", nil); err != nil {
			return Caller{}, err
		}
		caller.Credentials.ProjectID = options.SudoProjectID
	}
	if options.AllProjects {
		if err := s.check(caller, "all_tenants", nil); err != nil {
			return Caller{}, err
		}
		caller.AllProjects = true
	}
	if options.EditManagedRecords {
		if err := s.check(caller, "edit_managed_records", nil); err != nil {
			return Caller{}, err
		}
		caller.EditManagedRecords = true
	}
	if options.HardDelete {
		// Only a backend that keeps zone files acts on this option.
		if err := s.check(caller, "hard_delete", nil); err != nil {
			return Caller{}, err
		}
	}
	caller.DeleteShares = options.DeleteShares
	return caller, nil
}

// elevated acts as an administrator for the caller's project.
func (c Caller) elevated() Caller {
	c.Credentials.Roles = append(slices.Clone(c.Credentials.Roles), "admin")
	c.AllProjects, c.EditManagedRecords = true, true
	return c
}

func (c Caller) projectID() string { return c.Credentials.ProjectID }

// sees reports whether the caller's queries include a project's resources.
func (c Caller) sees(projectID string) bool {
	return c.AllProjects || c.projectID() == projectID
}

func (s *Service) check(caller Caller, action string, target policy.Target) error {
	if target == nil {
		target = policy.Target{}
	}
	err := s.policy.Enforce(action, target, caller.Credentials.Values())
	switch {
	case err == nil:
		return nil
	case errors.Is(err, policy.ErrInvalidScope):
		return &Error{Kind: KindInvalidTokenScope}
	default:
		return &Error{Kind: KindForbidden}
	}
}

func requireProject(caller Caller) error {
	if caller.projectID() == "" {
		return &Error{
			Kind:    KindMissingProjectID,
			Message: "A project ID must be specified when not using a project scoped token.",
		}
	}
	return nil
}

// ownedBy is a policy target. Like oslo.policy, it lets a caller without a
// project match a resource without one.
func ownedBy(projectID string) policy.Target {
	target := policy.Target{"project_id": nil, "tenant_id": nil}
	if projectID != "" {
		target["project_id"], target["tenant_id"] = projectID, projectID
	}
	return target
}
