package image

import "github.com/JSYoo5B/sandstack/internal/app/policy"

const glancePolicySource = "https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/"

const (
	adminOrProjectMember = "rule:context_is_admin or (role:member and project_id:%(project_id)s)"
	adminOrProjectReader = "rule:context_is_admin or (role:reader and project_id:%(project_id)s)"
	adminOrSharedReader  = "rule:context_is_admin or role:reader and " +
		"(project_id:%(project_id)s or project_id:%(member_id)s)"
	visibleImageCheck = "(project_id:%(project_id)s or project_id:%(member_id)s " +
		"or 'community':%(visibility)s or 'public':%(visibility)s or 'shared':%(visibility)s)"
)

var projectScope = []string{policy.ScopeProject}

const (
	metadefAdmin           = "rule:metadef_admin"
	adminOrNamespaceReader = "rule:context_is_admin or (role:reader and " +
		"(project_id:%(project_id)s or 'public':%(visibility)s))"
)

var policyRules = []policy.RuleDefault{
	{
		Name:   "default",
		Check:  "",
		Source: glancePolicySource + "base.py",
	},
	{
		Name:   "context_is_admin",
		Check:  "role:admin",
		Source: glancePolicySource + "base.py",
	},
	{
		Name:   "service_api",
		Check:  "role:service or role:admin",
		Source: glancePolicySource + "base.py",
	},
	{
		Name:       "add_image",
		Check:      "rule:context_is_admin or (role:member and project_id:%(project_id)s and project_id:%(owner)s)",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "delete_image",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "set_image_location",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "delete_image_location",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "get_image",
		Check:      "rule:context_is_admin or (role:reader and " + visibleImageCheck + ")",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "get_images",
		Check:      adminOrProjectReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "modify_image",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "publicize_image",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "communitize_image",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "download_image",
		Check:      "rule:context_is_admin or (role:member and " + visibleImageCheck + ")",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "download_from_store",
		Check:      "rule:context_is_admin or (role:member and " + visibleImageCheck + ")",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "fetch_image_location",
		Check:      "rule:service_api",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "upload_image",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "add_member",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "delete_member",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "get_member",
		Check:      adminOrSharedReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "get_members",
		Check:      adminOrSharedReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "modify_member",
		Check:      "rule:context_is_admin or (role:member and project_id:%(member_id)s)",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "deactivate",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "reactivate",
		Check:      adminOrProjectMember,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:       "import_info_detail",
		Check:      "rule:context_is_admin or rule:service_api",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "discovery.py",
	},
	{
		Name:       "cache_list",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "cache.py",
	},
	{
		Name:       "cache_image",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "cache.py",
	},
	{
		Name:       "cache_delete",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "cache.py",
	},
	{
		Name:       "list_cached_nodes",
		Check:      "rule:context_is_admin",
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "image.py",
	},
	{
		Name:   "metadef_admin",
		Check:  "rule:context_is_admin",
		Source: glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_namespace",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_namespaces",
		Check:      adminOrProjectReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "modify_metadef_namespace",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_namespace",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "delete_metadef_namespace",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "list_metadef_resource_types",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_resource_type",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_resource_type_association",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "remove_metadef_resource_type_association",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_property",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_properties",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_property",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "modify_metadef_property",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "remove_metadef_property",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_object",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_objects",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "modify_metadef_object",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_object",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "delete_metadef_object",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_tag",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "get_metadef_tags",
		Check:      adminOrNamespaceReader,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "modify_metadef_tag",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_tag",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "add_metadef_tags",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "delete_metadef_tag",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
	{
		Name:       "delete_metadef_tags",
		Check:      metadefAdmin,
		ScopeTypes: projectScope,
		Source:     glancePolicySource + "metadef.py",
	},
}
