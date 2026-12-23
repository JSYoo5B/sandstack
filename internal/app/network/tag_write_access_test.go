package network_test

import (
	"fmt"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tagWriteOperation struct {
	name  string
	apply func(*app.Service, tagCreateParent, app.TagWriteAccess) error
}

func tagWriteOperations() []tagWriteOperation {
	return []tagWriteOperation{
		{name: "replace", apply: func(s *app.Service, p tagCreateParent, a app.TagWriteAccess) error {
			return s.ReplaceResourceTagsWithAccess("owner", p.kind, p.id, []string{"existing"}, a)
		}},
		{name: "add", apply: func(s *app.Service, p tagCreateParent, a app.TagWriteAccess) error {
			return s.AddResourceTagWithAccess("owner", p.kind, p.id, "existing", a)
		}},
		{name: "remove-missing", apply: func(s *app.Service, p tagCreateParent, a app.TagWriteAccess) error {
			return s.RemoveResourceTagWithAccess("owner", p.kind, p.id, "missing", a)
		}},
		{name: "clear", apply: func(s *app.Service, p tagCreateParent, a app.TagWriteAccess) error {
			return s.ClearResourceTagsWithAccess("owner", p.kind, p.id, a)
		}},
	}
}

func TestTagWriteAccessReaderDenialAcrossAllParentsAndMethods(t *testing.T) {
	service, parents := newTagCreateParents(t)
	for _, parent := range parents {
		t.Run(parent.name, func(t *testing.T) {
			require.NoError(t, service.ReplaceResourceTags("owner", parent.kind, parent.id, []string{"existing"}))
			before := parent.attributes()
			for _, operation := range tagWriteOperations() {
				t.Run(operation.name, func(t *testing.T) {
					assert.ErrorIs(t, operation.apply(service, parent, app.TagWriteAccess{}), app.ErrTagResourceForbidden)
					assert.Equal(t, before, parent.attributes())
					tags, err := service.ResourceTags("owner", parent.kind, parent.id)
					require.NoError(t, err)
					assert.Equal(t, []string{"existing"}, tags)
				})
			}
			require.NoError(t, service.ClearResourceTags("owner", parent.kind, parent.id))
			before = parent.attributes()
			assert.ErrorIs(t, service.ReplaceResourceTagsWithAccess("owner", parent.kind, parent.id, nil, app.TagWriteAccess{}),
				app.ErrTagResourceForbidden)
			assert.ErrorIs(t, service.ClearResourceTagsWithAccess("owner", parent.kind, parent.id, app.TagWriteAccess{}),
				app.ErrTagResourceForbidden)
			assert.Equal(t, before, parent.attributes(), "empty writes still require a role")
		})
	}
}

// The same bounded owned-parent gate applies to PUT and DELETE. The native
// cross-project network-owner exception on port DELETE is outside this subset.
func TestTagWriteAccessMemberAdminAndPortAdvsvc(t *testing.T) {
	for _, role := range []struct {
		name   string
		access app.TagWriteAccess
	}{
		{"member", app.TagWriteAccess{Member: true}},
		{"admin", app.TagWriteAccess{Admin: true}},
		{"advsvc", app.TagWriteAccess{Advsvc: true}},
	} {
		t.Run(role.name, func(t *testing.T) {
			service, parents := newTagCreateParents(t)
			for _, parent := range parents {
				t.Run(parent.name, func(t *testing.T) {
					if role.access.Advsvc && parent.kind != app.TagPort {
						before := parent.attributes()
						for _, operation := range tagWriteOperations() {
							assert.ErrorIs(t, operation.apply(service, parent, role.access), app.ErrTagResourceForbidden)
						}
						assert.Equal(t, before, parent.attributes())
						return
					}
					require.NoError(t, service.ReplaceResourceTagsWithAccess("owner", parent.kind, parent.id, []string{"existing"}, role.access))
					before := parent.attributes()
					require.NoError(t, service.AddResourceTagWithAccess("owner", parent.kind, parent.id, "existing", role.access))
					assert.Equal(t, before, parent.attributes(), "idempotent add does not revise the parent")
					require.NoError(t, service.AddResourceTagWithAccess("owner", parent.kind, parent.id, "second", role.access))
					require.NoError(t, service.RemoveResourceTagWithAccess("owner", parent.kind, parent.id, "second", role.access))
					before = parent.attributes()
					assert.ErrorIs(t, service.RemoveResourceTagWithAccess("owner", parent.kind, parent.id, "missing", role.access), app.ErrTagNotFound)
					assert.Equal(t, before, parent.attributes())
					require.NoError(t, service.ClearResourceTagsWithAccess("owner", parent.kind, parent.id, role.access))
					before = parent.attributes()
					require.NoError(t, service.ClearResourceTagsWithAccess("owner", parent.kind, parent.id, role.access))
					require.NoError(t, service.ReplaceResourceTagsWithAccess("owner", parent.kind, parent.id, nil, role.access))
					assert.Equal(t, before, parent.attributes())
					tags, err := service.ResourceTags("owner", parent.kind, parent.id)
					require.NoError(t, err)
					assert.Empty(t, tags)
				})
			}
		})
	}
}

func TestTagWriteAccessParentAndLimitPrecedence(t *testing.T) {
	service, parents := newTagCreateParents(t)
	overLimit := make([]string, app.MaxResourceTags+1)
	for index := range overLimit {
		overLimit[index] = fmt.Sprintf("tag-%02d", index)
	}
	member := app.TagWriteAccess{Member: true}
	for _, parent := range parents {
		t.Run(parent.name, func(t *testing.T) {
			for _, operation := range tagWriteOperations() {
				missing := parent
				missing.id = "missing"
				assert.ErrorIs(t, operation.apply(service, missing, app.TagWriteAccess{}), app.ErrTagResourceNotFound)
			}
			foreignError := app.ErrTagResourceForbidden
			if parent.kind == app.TagSecurityGroup {
				foreignError = app.ErrTagResourceNotFound
			}
			assert.ErrorIs(t, service.ReplaceResourceTagsWithAccess("foreign", parent.kind, parent.id, overLimit, member), foreignError)
			assert.ErrorIs(t, service.ReplaceResourceTagsWithAccess("foreign", parent.kind, parent.id, overLimit, app.TagWriteAccess{Admin: true}), app.ErrTagLimitExceeded)
			before := parent.attributes()
			assert.ErrorIs(t, service.ReplaceResourceTagsWithAccess("owner", parent.kind, parent.id, overLimit, app.TagWriteAccess{}), app.ErrTagResourceForbidden)
			assert.ErrorIs(t, service.ReplaceResourceTagsWithAccess("owner", parent.kind, parent.id, overLimit, member), app.ErrTagLimitExceeded)
			assert.Equal(t, before, parent.attributes())
			require.NoError(t, service.ReplaceResourceTags("owner", parent.kind, parent.id, overLimit[:app.MaxResourceTags]))
			before = parent.attributes()
			assert.ErrorIs(t, service.AddResourceTagWithAccess("owner", parent.kind, parent.id, "new-over-limit", app.TagWriteAccess{}), app.ErrTagResourceForbidden)
			assert.ErrorIs(t, service.AddResourceTagWithAccess("owner", parent.kind, parent.id, "new-over-limit", member), app.ErrTagLimitExceeded)
			assert.Equal(t, before, parent.attributes())
			tags, err := service.ResourceTags("owner", parent.kind, parent.id)
			require.NoError(t, err)
			assert.Len(t, tags, app.MaxResourceTags)
		})
	}
}
