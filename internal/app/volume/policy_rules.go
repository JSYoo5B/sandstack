package volume

import "github.com/JSYoo5B/sandstack/internal/app/policy"

const cinderPolicySource = "https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/"

const contextIsAdminRule = "context_is_admin"

var policyRules = []policy.RuleDefault{
	{
		Name:   "context_is_admin",
		Check:  "role:admin",
		Source: cinderPolicySource + "base.py",
	},
	{
		Name:   "admin_api",
		Check:  "is_admin:True or (role:admin and is_admin_project:True)",
		Source: cinderPolicySource + "base.py",
	},
	{
		Name:   "xena_system_admin_or_project_reader",
		Check:  "(role:admin) or (role:reader and project_id:%(project_id)s)",
		Source: cinderPolicySource + "base.py",
	},
	{
		Name:   "xena_system_admin_or_project_member",
		Check:  "(role:admin) or (role:member and project_id:%(project_id)s)",
		Source: cinderPolicySource + "base.py",
	},
	{
		Name:   "volume:attachment_create",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "attachments.py",
	},
	{
		Name:   "volume:attachment_update",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "attachments.py",
	},
	{
		Name:   "volume:attachment_delete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "attachments.py",
	},
	{
		Name:   "volume:multiattach_bootable_volume",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "attachments.py",
	},
	{
		Name:   "volume:attachment_complete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "attachments.py",
	},
	{
		Name:   "backup:get_all",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:create",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:get",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:update",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:delete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:restore",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "clusters:get_all",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "clusters.py",
	},
	{
		Name:   "clusters:get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "clusters.py",
	},
	{
		Name:   "clusters:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "clusters.py",
	},
	{
		Name:   "group:get_all_group_snapshots",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "group_snapshots.py",
	},
	{
		Name:   "group:create_group_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_snapshots.py",
	},
	{
		Name:   "group:get_group_snapshot",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "group_snapshots.py",
	},
	{
		Name:   "group:delete_group_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_snapshots.py",
	},
	{
		Name:   "group:group_snapshot_project_attribute",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_snapshots.py",
	},
	{
		Name:   "group:reset_group_snapshot_status",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_snapshot_actions.py",
	},
	{
		Name:   "group:group_types:create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types_specs:get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types_specs:get_all",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types_specs:create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types_specs:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:group_types_specs:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:access_group_types_specs",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_types.py",
	},
	{
		Name:   "group:get_all",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "groups.py",
	},
	{
		Name:   "group:create",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "groups.py",
	},
	{
		Name:   "group:get",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "groups.py",
	},
	{
		Name:   "group:update",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "groups.py",
	},
	{
		Name:   "group:delete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "group:group_project_attribute",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "groups.py",
	},
	{
		Name:   "group:reset_status",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "group:enable_replication",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "group:disable_replication",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "group:failover_replication",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "group:list_replication_targets",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "group_actions.py",
	},
	{
		Name:   "snapshot_extension:list_manageable",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_snapshots.py",
	},
	{
		Name:   "snapshot_extension:snapshot_manage",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_snapshots.py",
	},
	{
		Name:   "volume_extension:list_manageable",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_volumes.py",
	},
	{
		Name:   "volume_extension:volume_manage",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_volumes.py",
	},
	{
		Name:   "message:get_all",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "messages.py",
	},
	{
		Name:   "message:get",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "messages.py",
	},
	{
		Name:   "message:delete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "messages.py",
	},
	{
		Name:   "limits_extension:used_limits",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "limits.py",
	},
	{
		Name:   "volume_extension:quotas:show",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "quotas.py",
	},
	{
		Name:   "volume_extension:quotas:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "quotas.py",
	},
	{
		Name:   "volume_extension:quotas:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "quotas.py",
	},
	{
		Name:   "volume_extension:services:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "services.py",
	},
	{
		Name:   "volume:get_snapshot_metadata",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "snapshot_metadata.py",
	},
	{
		Name:   "volume:update_snapshot_metadata",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshot_metadata.py",
	},
	{
		Name:   "volume:delete_snapshot_metadata",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshot_metadata.py",
	},
	{
		Name:   "volume_extension:extended_snapshot_attributes",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume:get_all_snapshots",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume:create_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume:get_snapshot",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume:update_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume:delete_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshots.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:index",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:show",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume:extend",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:extend_attached_volume",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:revert_to_snapshot",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:reimage",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:reimage_reserved",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:retype",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:update_readonly_flag",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:upload_public",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:upload_image",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:roll_detaching",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:reserve",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:unreserve",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:begin_detaching",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:attach",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:detach",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume:get_volume_metadata",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume:create_volume_metadata",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume:update_volume_metadata",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume:delete_volume_metadata",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume:get_all_transfers",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_transfer.py",
	},
	{
		Name:   "volume:create_transfer",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_transfer.py",
	},
	{
		Name:   "volume:get_transfer",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_transfer.py",
	},
	{
		Name:   "volume:accept_transfer",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_transfer.py",
	},
	{
		Name:   "volume:delete_transfer",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_transfer.py",
	},
	{
		Name:   "volume_extension:type_get",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:type_get_all",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume:multiattach",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:create",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:create_from_image",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume_extension:volume_host_attribute",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume_extension:volume_tenant_attribute",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume_extension:volume_mig_status_attribute",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume_extension:volume_encryption_metadata",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:get",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:get_all",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:update",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:delete",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "volume:force_delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volumes.py",
	},
	{
		Name:   "workers:cleanup",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "workers.py",
	},
	{
		Name:   "backup:backup_project_attribute",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "volume_extension:types_extra_specs:read_sensitive",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "type_extra_specs.py",
	},
	{
		Name:   "volume_extension:volume_type_access",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_access.py",
	},
	{
		Name:   "volume_extension:volume_type_access:addProjectAccess",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_access.py",
	},
	{
		Name:   "volume_extension:volume_type_access:removeProjectAccess",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_access.py",
	},
	{
		Name:   "volume_extension:volume_type_access:get_all_for_type",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_access.py",
	},
	{
		Name:   "volume_extension:type_create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:type_update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:type_delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:access_types_extra_specs",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:volume_type_encryption:create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:volume_type_encryption:get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:volume_type_encryption:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:volume_type_encryption:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:access_types_qos_specs_id",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_type.py",
	},
	{
		Name:   "volume_extension:volume_actions:initialize_connection",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_actions:terminate_connection",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:reset_status",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:force_delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:qos_specs_manage:get_all",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "qos_specs.py",
	},
	{
		Name:   "volume_extension:qos_specs_manage:get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "qos_specs.py",
	},
	{
		Name:   "volume_extension:qos_specs_manage:create",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "qos_specs.py",
	},
	{
		Name:   "volume_extension:qos_specs_manage:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "qos_specs.py",
	},
	{
		Name:   "volume_extension:qos_specs_manage:delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "qos_specs.py",
	},
	{
		Name:   "volume_extension:volume_unmanage",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_volumes.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:migrate_volume",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:extend_volume_completion",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:force_detach",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "volume_extension:volume_admin_actions:migrate_volume_completion",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "volume_actions.py",
	},
	{
		Name:   "snapshot_extension:snapshot_actions:update_snapshot_status",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "snapshot_actions.py",
	},
	{
		Name:   "snapshot_extension:snapshot_unmanage",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "manageable_snapshots.py",
	},
	{
		Name:   "volume_extension:volume_image_metadata:show",
		Check:  "rule:xena_system_admin_or_project_reader",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume_extension:volume_image_metadata:set",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume_extension:volume_image_metadata:remove",
		Check:  "rule:xena_system_admin_or_project_member",
		Source: cinderPolicySource + "volume_metadata.py",
	},
	{
		Name:   "volume_extension:snapshot_admin_actions:reset_status",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "snapshot_actions.py",
	},
	{
		Name:   "volume_extension:snapshot_admin_actions:force_delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "snapshot_actions.py",
	},
	{
		Name:   "volume_extension:backup_admin_actions:reset_status",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "backup_actions.py",
	},
	{
		Name:   "volume_extension:backup_admin_actions:force_delete",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "backup_actions.py",
	},
	{
		Name:   "volume_extension:default_set_or_update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "default_types.py",
	},
	{
		Name:   "volume_extension:default_get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "default_types.py",
	},
	{
		Name:   "volume_extension:default_get_all",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "default_types.py",
	},
	{
		Name:   "volume_extension:default_unset",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "default_types.py",
	},
	{
		Name:   "scheduler_extension:scheduler_stats:get_pools",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "scheduler_stats.py",
	},
	{
		Name:   "volume_extension:capabilities",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "capabilities.py",
	},
	{
		Name:   "volume_extension:hosts",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "hosts.py",
	},
	{
		Name:   "volume_extension:services:index",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "services.py",
	},
	{
		Name:   "volume:freeze_host",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "services.py",
	},
	{
		Name:   "volume:thaw_host",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "services.py",
	},
	{
		Name:   "volume:failover_host",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "services.py",
	},
	{
		Name:   "volume_extension:quota_classes:get",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "quota_class.py",
	},
	{
		Name:   "volume_extension:quota_classes:update",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "quota_class.py",
	},
	{
		Name:   "backup:backup-import",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "backups.py",
	},
	{
		Name:   "backup:export-import",
		Check:  "rule:admin_api",
		Source: cinderPolicySource + "backups.py",
	},
}
