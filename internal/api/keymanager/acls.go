package keymanager

import (
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L602-L636
var aclSchema = schema{
	types: []string{"object"}, concealed: true, closed: true,
	fields: []field{{"read", schema{
		types: []string{"object"}, closed: true,
		fields: []field{
			{"users", schema{types: []string{"array"}, firstItemOnly: true, items: &schema{
				types: []string{"string"}, maxLength: 255,
			}}},
			{"project-access", schema{types: []string{"boolean"}}},
		},
	}}},
}

// aclTarget is the secret or container whose ACL a request addresses.
type aclTarget struct {
	acl    func(*call) *domain.ACL
	set    func(c *call, change domain.ACLChange, replace bool) error
	remove func(*call) error
	ref    func(*call) string
}

var (
	secretACLMethods = aclMethods("SecretACL(s)", "secret_acls", allowSecret, aclTarget{
		acl: func(c *call) *domain.ACL { return c.secret.ACL },
		set: func(c *call, change domain.ACLChange, replace bool) error {
			return c.service.SetSecretACL(c.secret.ID, change, replace)
		},
		remove: func(c *call) error { return c.service.DeleteSecretACL(c.secret.ID) },
		ref:    func(c *call) string { return c.ref("secrets", c.secret.ID, "acl") },
	})
	containerACLMethods = aclMethods("ContainerACL(s)", "container_acls", allowContainer, aclTarget{
		acl: func(c *call) *domain.ACL { return c.container.ACL },
		set: func(c *call, change domain.ACLChange, replace bool) error {
			return c.service.SetContainerACL(c.container.ID, change, replace)
		},
		remove: func(c *call) error { return c.service.DeleteContainerACL(c.container.ID) },
		ref:    func(c *call) string { return c.ref("containers", c.container.ID, "acl") },
	})
)

func aclMethods(name, rule string, allow func(string) func(*call) bool, target aclTarget) methods {
	change := func(replace bool) action {
		return action{
			operation: name + " Update", allowed: allow(rule + ":put_patch"), contentTypes: jsonOnly,
			serve: func(c *call) error { return c.changeACL(target, replace) },
		}
	}
	return methods{
		http.MethodGet: {operation: name + " retrieval", allowed: allow(rule + ":get"), serve: func(c *call) error {
			return c.json(http.StatusOK, map[string]any{"read": aclView(target.acl(c))})
		}},
		http.MethodPut:   change(true),
		http.MethodPatch: change(false),
		http.MethodDelete: {operation: name + " deletion", allowed: allow(rule + ":delete"), serve: func(c *call) error {
			if err := target.remove(c); err != nil {
				return err
			}
			return c.json(http.StatusOK, nil)
		}},
	}
}

func aclView(acl *domain.ACL) map[string]any {
	if acl == nil {
		return map[string]any{"project-access": true}
	}
	return map[string]any{
		"project-access": acl.ProjectAccess,
		"users":          append([]string{}, acl.Users...),
		"created":        isoformat(acl.CreatedAt),
		"updated":        isoformat(acl.UpdatedAt),
	}
}

// changeACL replaces the ACL with PUT and merges with PATCH. An empty read
// entry counts as absent: PUT then removes the ACL and PATCH changes nothing.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/acls.py#L72-L181
func (c *call) changeACL(target aclTarget, replace bool) error {
	body, err := c.readBody("ACL", aclSchema)
	if err != nil {
		return err
	}
	read, _ := body["read"].(map[string]any)
	switch {
	case len(read) > 0:
		change, ok := parseACLChange(read)
		if !ok {
			return unexpected()
		}
		err = target.set(c, change, replace)
	case replace:
		err = target.remove(c)
	}
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, map[string]any{"acl_ref": target.ref(c)})
}

func parseACLChange(read map[string]any) (domain.ACLChange, bool) {
	var change domain.ACLChange
	if access, ok := read["project-access"].(bool); ok {
		change.ProjectAccess = &access
	}
	if listed, ok := read["users"].([]any); ok {
		users := make([]string, len(listed))
		for i, user := range listed {
			// The schema checks only the first user, as Barbican's does.
			if users[i], ok = user.(string); !ok {
				return change, false
			}
		}
		change.Users = &users
	}
	return change, true
}
