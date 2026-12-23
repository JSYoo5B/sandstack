package network_test

import (
	"net/netip"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTagReadAccessRolesAcrossPrivateParents(t *testing.T) {
	for _, role := range []struct {
		name   string
		access app.TagReadAccess
	}{
		{"reader", app.TagReadAccess{Reader: true}},
		{"admin", app.TagReadAccess{Admin: true}},
		{"advsvc", app.TagReadAccess{Advsvc: true}},
		{"service-or-custom", app.TagReadAccess{}},
	} {
		t.Run(role.name, func(t *testing.T) {
			service, parents := newTagCreateParents(t)
			for _, parent := range parents {
				t.Run(parent.name, func(t *testing.T) {
					require.NoError(t, service.ReplaceResourceTags("owner", parent.kind, parent.id, []string{"existing"}))
					before := parent.attributes()
					tags, err := service.ResourceTagsWithAccess("owner", parent.kind, parent.id, role.access)
					allowed := role.access.Reader || role.access.Admin ||
						(role.access.Advsvc && (parent.kind == app.TagNetwork || parent.kind == app.TagPort))
					if allowed {
						require.NoError(t, err)
						assert.Equal(t, []string{"existing"}, tags)
						tags[0] = "detached"
						require.NoError(t, service.CheckResourceTagWithAccess("owner", parent.kind, parent.id, "existing", role.access))
						assert.ErrorIs(t, service.CheckResourceTagWithAccess("owner", parent.kind, parent.id, "missing", role.access), app.ErrTagNotFound)
					} else {
						assert.ErrorIs(t, err, app.ErrTagResourceForbidden)
						assert.ErrorIs(t, service.CheckResourceTagWithAccess("owner", parent.kind, parent.id, "existing", role.access), app.ErrTagResourceForbidden)
						assert.ErrorIs(t, service.CheckResourceTagWithAccess("owner", parent.kind, parent.id, "missing", role.access), app.ErrTagResourceForbidden)
					}
					assert.Equal(t, before, parent.attributes())
					current, err := service.ResourceTags("owner", parent.kind, parent.id)
					require.NoError(t, err, "the original wrapper remains a trusted reader")
					assert.Equal(t, []string{"existing"}, current)
				})
			}
		})
	}
}

func TestTagReadAccessEmptyTagsStillRequireRoleAndParentsComeFirst(t *testing.T) {
	service, parents := newTagCreateParents(t)
	for _, parent := range parents {
		t.Run(parent.name, func(t *testing.T) {
			before := parent.attributes()
			_, err := service.ResourceTagsWithAccess("owner", parent.kind, parent.id, app.TagReadAccess{})
			assert.ErrorIs(t, err, app.ErrTagResourceForbidden)
			assert.ErrorIs(t, service.CheckResourceTagWithAccess("owner", parent.kind, parent.id, "missing", app.TagReadAccess{}), app.ErrTagResourceForbidden)
			_, err = service.ResourceTagsWithAccess("owner", parent.kind, "missing", app.TagReadAccess{})
			assert.ErrorIs(t, err, app.ErrTagResourceNotFound)
			assert.ErrorIs(t, service.CheckResourceTagWithAccess("owner", parent.kind, "missing", "missing", app.TagReadAccess{}), app.ErrTagResourceNotFound)
			foreignError := app.ErrTagResourceForbidden
			if parent.kind == app.TagSecurityGroup {
				foreignError = app.ErrTagResourceNotFound
			}
			_, err = service.ResourceTagsWithAccess("foreign", parent.kind, parent.id, app.TagReadAccess{Reader: true, Advsvc: true})
			assert.ErrorIs(t, err, foreignError, "role flags do not expand parent visibility")
			_, err = service.ResourceTagsWithAccess("foreign", parent.kind, parent.id, app.TagReadAccess{Admin: true})
			assert.NoError(t, err)
			assert.Equal(t, before, parent.attributes())
		})
	}
}

func TestTagReadAccessSharedNetworkAndSubnetBypassWithoutRoles(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	subnet, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{CIDR: netip.MustParsePrefix("10.42.0.0/24")})
	require.NoError(t, err)
	for _, resource := range []struct {
		kind app.TagResource
		id   string
	}{{app.TagNetwork, fixtureID(1000)}, {app.TagSubnet, subnet.ID}} {
		require.NoError(t, service.ReplaceResourceTags("owner", resource.kind, resource.id, []string{"shared"}))
	}
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "target"))
	require.NoError(t, err)
	beforeNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeSubnet, err := service.GetSubnet("owner", subnet.ID)
	require.NoError(t, err)
	beforeQuota := service.QuotaDetails("owner")
	for _, resource := range []struct {
		kind app.TagResource
		id   string
	}{{app.TagNetwork, fixtureID(1000)}, {app.TagSubnet, subnet.ID}} {
		tags, err := service.ResourceTagsWithAccess("target", resource.kind, resource.id, app.TagReadAccess{})
		require.NoError(t, err)
		assert.Equal(t, []string{"shared"}, tags)
		require.NoError(t, service.CheckResourceTagWithAccess("target", resource.kind, resource.id, "shared", app.TagReadAccess{}))
		_, err = service.ResourceTagsWithAccess("owner", resource.kind, resource.id, app.TagReadAccess{})
		assert.ErrorIs(t, err, app.ErrTagResourceForbidden, "ownership alone is not a reader-role bypass")
	}
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "*"))
	require.NoError(t, err)
	for _, resource := range []struct {
		kind app.TagResource
		id   string
	}{{app.TagNetwork, fixtureID(1000)}, {app.TagSubnet, subnet.ID}} {
		tags, err := service.ResourceTagsWithAccess("", resource.kind, resource.id, app.TagReadAccess{})
		require.NoError(t, err, "wildcard sharing retains existing unscoped visibility")
		assert.Equal(t, []string{"shared"}, tags)
	}
	// Network policy creation itself revises the network, so compare each read
	// group against the snapshot taken after its corresponding policy update.
	afterNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, beforeNetwork.RevisionNumber+1, afterNetwork.RevisionNumber)
	afterSubnet, err := service.GetSubnet("owner", subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, beforeSubnet, afterSubnet)
	assert.Equal(t, beforeQuota.Used.Subnet, service.QuotaDetails("owner").Used.Subnet)
}

func TestTagReadAccessExternalNetworkAndSubnetRetainUnscopedBypass(t *testing.T) {
	_, external, subnet, service := newExternalNetworkFixture("203.0.113.0/29")
	for _, resource := range []struct {
		kind app.TagResource
		id   string
	}{{app.TagNetwork, external.ID}, {app.TagSubnet, subnet.ID}} {
		require.NoError(t, service.ReplaceResourceTags("admin", resource.kind, resource.id, []string{"external"}))
		for _, project := range []string{"owner", "target", ""} {
			tags, err := service.ResourceTagsWithAccess(project, resource.kind, resource.id, app.TagReadAccess{})
			require.NoError(t, err)
			assert.Equal(t, []string{"external"}, tags)
			require.NoError(t, service.CheckResourceTagWithAccess(project, resource.kind, resource.id, "external", app.TagReadAccess{}))
			assert.ErrorIs(t, service.CheckResourceTagWithAccess(project, resource.kind, resource.id, "missing", app.TagReadAccess{}), app.ErrTagNotFound)
		}
	}
}

func TestTagReadAccessSharedSecurityGroupBypassIsCallerRelativeAndReadOnly(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "shared", "", true)
	require.NoError(t, err)
	require.NoError(t, service.ReplaceResourceTags("owner", app.TagSecurityGroup, group.ID, []string{"shared"}))
	_, err = service.CreateRBACPolicy("owner", groupShareRequest(group.ID, "target"))
	require.NoError(t, err)
	before, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	beforeQuota := service.QuotaDetails("target")
	tags, err := service.ResourceTagsWithAccess("target", app.TagSecurityGroup, group.ID, app.TagReadAccess{})
	require.NoError(t, err)
	assert.Equal(t, []string{"shared"}, tags)
	tags[0] = "detached"
	require.NoError(t, service.CheckResourceTagWithAccess("target", app.TagSecurityGroup, group.ID, "shared", app.TagReadAccess{}))
	_, err = service.ResourceTagsWithAccess("owner", app.TagSecurityGroup, group.ID, app.TagReadAccess{})
	assert.ErrorIs(t, err, app.ErrTagResourceForbidden)
	after, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeQuota, service.QuotaDetails("target"))
}
