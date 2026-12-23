package network_test

import (
	"fmt"
	"net/netip"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tagCreateParent struct {
	name       string
	kind       app.TagResource
	id         string
	attributes func() domain.StandardAttributes
}

func newTagCreateParents(t *testing.T) (*app.Service, []tagCreateParent) {
	t.Helper()
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{CIDR: netip.MustParsePrefix("10.42.0.0/24")})
	require.NoError(t, err)
	port, err := service.CreatePort(seed.ProjectID, seed.ID, "tagged-port", false, nil)
	require.NoError(t, err)
	router, err := service.CreateRouter(seed.ProjectID, "tagged-router", "", true)
	require.NoError(t, err)
	group, err := service.CreateSecurityGroup(seed.ProjectID, "tagged-group", "", true)
	require.NoError(t, err)
	floating, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	return service, []tagCreateParent{
		{name: "network", kind: app.TagNetwork, id: seed.ID, attributes: func() domain.StandardAttributes {
			current, err := service.Get(seed.ProjectID, seed.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
		{name: "subnet", kind: app.TagSubnet, id: subnet.ID, attributes: func() domain.StandardAttributes {
			current, err := service.GetSubnet(seed.ProjectID, subnet.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
		{name: "port", kind: app.TagPort, id: port.ID, attributes: func() domain.StandardAttributes {
			current, err := service.GetPort(seed.ProjectID, port.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
		{name: "router", kind: app.TagRouter, id: router.ID, attributes: func() domain.StandardAttributes {
			current, err := service.GetRouter(seed.ProjectID, router.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
		{name: "security-group", kind: app.TagSecurityGroup, id: group.ID, attributes: func() domain.StandardAttributes {
			current, err := service.GetSecurityGroup(seed.ProjectID, group.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
		{name: "floating-ip", kind: app.TagFloatingIP, id: floating.ID, attributes: func() domain.StandardAttributes {
			current, err := service.GetFloatingIP(seed.ProjectID, floating.ID)
			require.NoError(t, err)
			return current.StandardAttributes
		}},
	}
}

// The project member/admin policy covers all six parents; only ports add the
// legacy advsvc alternative. Plain service and reader roles set no access flag.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L362-L380
func TestTagCreateAccessRolesAcrossAllParentTypes(t *testing.T) {
	for _, role := range []struct {
		name   string
		access app.TagWriteAccess
	}{
		{"member", app.TagWriteAccess{Member: true}},
		{"admin", app.TagWriteAccess{Admin: true}},
		{"advsvc", app.TagWriteAccess{Advsvc: true}},
		{"reader-or-service", app.TagWriteAccess{}},
	} {
		t.Run(role.name, func(t *testing.T) {
			service, parents := newTagCreateParents(t)
			for _, parent := range parents {
				t.Run(parent.name, func(t *testing.T) {
					before := parent.attributes()
					err := service.AddResourceTagsWithAccess("owner", parent.kind, parent.id, []string{"new", "new"}, role.access)
					allowed := role.access.Member || role.access.Admin || (parent.kind == app.TagPort && role.access.Advsvc)
					if allowed {
						require.NoError(t, err)
					} else {
						require.ErrorIs(t, err, app.ErrTagResourceForbidden)
					}
					tags, err := service.ResourceTags("owner", parent.kind, parent.id)
					require.NoError(t, err)
					if allowed {
						assert.Equal(t, []string{"new"}, tags)
						assert.Equal(t, before.RevisionNumber+1, parent.attributes().RevisionNumber)
					} else {
						assert.Empty(t, tags)
						assert.Equal(t, before, parent.attributes())
					}
				})
			}
		})
	}
}

func TestTagCreateAccessNoOpRequestsStillRequireRole(t *testing.T) {
	service, parents := newTagCreateParents(t)
	for _, parent := range parents {
		t.Run(parent.name, func(t *testing.T) {
			require.NoError(t, service.AddResourceTags("owner", parent.kind, parent.id, []string{"existing"}),
				"the existing helper remains a trusted member path")
			before := parent.attributes()
			for _, tags := range [][]string{nil, {}, {"existing", "existing"}} {
				assert.ErrorIs(t, service.AddResourceTagsWithAccess("owner", parent.kind, parent.id, tags, app.TagWriteAccess{}),
					app.ErrTagResourceForbidden)
				assert.Equal(t, before, parent.attributes())
				require.NoError(t, service.AddResourceTagsWithAccess("owner", parent.kind, parent.id, tags, app.TagWriteAccess{Member: true}))
				assert.Equal(t, before, parent.attributes(), "allowed no-op does not revise the parent")
			}
			tags, err := service.ResourceTags("owner", parent.kind, parent.id)
			require.NoError(t, err)
			assert.Equal(t, []string{"existing"}, tags)
		})
	}
}

// The controller obtains the parent and enforces policy before checking the
// requested tag count. This unit retains its existing owner-only parent subset.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/extensions/tagging.py#L228-L246
func TestTagCreateAccessParentLookupPrecedesRoleAndRolePrecedesLimit(t *testing.T) {
	service, parents := newTagCreateParents(t)
	overLimit := make([]string, app.MaxResourceTags+1)
	for index := range overLimit {
		overLimit[index] = fmt.Sprintf("tag-%02d", index)
	}
	for _, parent := range parents {
		t.Run(parent.name, func(t *testing.T) {
			before := parent.attributes()
			assert.ErrorIs(t, service.AddResourceTagsWithAccess("owner", parent.kind, "missing", overLimit, app.TagWriteAccess{}),
				app.ErrTagResourceNotFound)
			foreignError := app.ErrTagResourceForbidden
			if parent.kind == app.TagSecurityGroup {
				foreignError = app.ErrTagResourceNotFound
			}
			assert.ErrorIs(t, service.AddResourceTagsWithAccess("foreign", parent.kind, parent.id, overLimit, app.TagWriteAccess{Member: true}),
				foreignError)
			assert.ErrorIs(t, service.AddResourceTagsWithAccess("foreign", parent.kind, parent.id, overLimit, app.TagWriteAccess{Admin: true}),
				app.ErrTagLimitExceeded)
			assert.ErrorIs(t, service.AddResourceTagsWithAccess("owner", parent.kind, parent.id, overLimit, app.TagWriteAccess{}),
				app.ErrTagResourceForbidden)
			assert.ErrorIs(t, service.AddResourceTagsWithAccess("owner", parent.kind, parent.id, overLimit, app.TagWriteAccess{Member: true}),
				app.ErrTagLimitExceeded)
			assert.Equal(t, before, parent.attributes())
			tags, err := service.ResourceTags("owner", parent.kind, parent.id)
			require.NoError(t, err)
			assert.Empty(t, tags)
		})
	}
}
