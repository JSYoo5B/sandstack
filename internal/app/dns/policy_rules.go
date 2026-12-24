package dns

import "github.com/JSYoo5B/sandstack/internal/app/policy"

const (
	admin         = "role:admin"
	projectMember = "role:member and project_id:%(project_id)s"
	projectReader = "role:reader and project_id:%(project_id)s"

	adminOrMember = "(" + admin + ") or (" + projectMember + ")"
	adminOrReader = "(" + admin + ") or (" + projectReader + ")"
	allTenants    = "(True:%(all_tenants)s and role:reader)"
	sharedZone    = "('True':%(zone_shared)s)"
	transferParty = "(" + adminOrMember + ") or project_id:%(target_project_id)s or None:%(target_project_id)s"

	primaryMember  = "(" + projectMember + ") and ('PRIMARY':%(zone_type)s)"
	primaryAdmin   = "(" + admin + ") and ('PRIMARY':%(zone_type)s)"
	secondaryAdmin = "(" + admin + ") and ('SECONDARY':%(zone_type)s)"
	primaryShared  = sharedZone + " and ('PRIMARY':%(zone_type)s)"
	recordSetOwner = "role:member and (project_id:%(recordset_project_id)s) and ('PRIMARY':%(zone_type)s)"

	createRecordSet = primaryMember + " or " + primaryAdmin + " or " + secondaryAdmin + " or " + primaryShared
	changeRecordSet = primaryMember + " or " + primaryAdmin + " or " + secondaryAdmin + " or " + recordSetOwner
)

const policySource = "https://github.com/openstack/designate/blob/" +
	"3efefa27fd3840492730a4e8d0381f155eeb305a/designate/common/policies/"

func rule(name, check, file string) policy.RuleDefault {
	return policy.RuleDefault{
		Name: name, Check: check, ScopeTypes: []string{policy.ScopeProject}, Source: policySource + file,
	}
}

var policyRules = []policy.RuleDefault{
	rule("all_tenants", admin, "context.py"),
	rule("edit_managed_records", admin, "context.py"),
	rule("use_sudo", admin, "context.py"),
	rule("hard_delete", admin, "context.py"),
	rule("get_quotas", adminOrReader+" or "+allTenants, "quota.py"),
	rule("set_quota", admin, "quota.py"),
	rule("reset_quotas", admin, "quota.py"),
	rule("create_zone", adminOrMember, "zone.py"),
	rule("get_zone", adminOrReader+" or "+sharedZone, "zone.py"),
	rule("get_zone_ns_records", adminOrReader, "zone.py"),
	rule("find_zones", adminOrReader, "zone.py"),
	rule("update_zone", adminOrMember, "zone.py"),
	rule("delete_zone", adminOrMember, "zone.py"),
	rule("abandon_zone", admin, "zone.py"),
	rule("xfr_zone", adminOrMember, "zone.py"),
	rule("pool_move_zone", admin, "zone.py"),
	rule("find_pools", admin, "pool.py"),
	rule("get_pool", admin, "pool.py"),
	rule("find_records", adminOrReader, "record.py"),
	rule("set_floatingip_reverse", adminOrMember, "record.py"),
	rule("create_recordset", createRecordSet, "recordset.py"),
	rule("get_recordset", adminOrReader+" or "+sharedZone, "recordset.py"),
	rule("find_recordsets", adminOrReader, "recordset.py"),
	rule("update_recordset", changeRecordSet, "recordset.py"),
	rule("delete_recordset", changeRecordSet, "recordset.py"),
	rule("create_zone_transfer_request", adminOrMember, "zone_transfer_request.py"),
	rule("get_zone_transfer_request", transferParty, "zone_transfer_request.py"),
	rule("get_zone_transfer_request_detailed", adminOrReader, "zone_transfer_request.py"),
	{Name: "find_zone_transfer_requests", Check: "@", Source: policySource + "zone_transfer_request.py"},
	rule("update_zone_transfer_request", adminOrMember, "zone_transfer_request.py"),
	rule("delete_zone_transfer_request", adminOrMember, "zone_transfer_request.py"),
	rule("create_zone_transfer_accept", transferParty, "zone_transfer_accept.py"),
	rule("get_zone_transfer_accept", adminOrReader, "zone_transfer_accept.py"),
	rule("find_zone_transfer_accepts", admin, "zone_transfer_accept.py"),
	rule("get_zone_share", adminOrMember, "shared_zones.py"),
	rule("share_zone", adminOrMember, "shared_zones.py"),
	{Name: "find_zone_shares", Check: "@", Source: policySource + "shared_zones.py"},
	rule("find_project_zone_share", adminOrMember, "shared_zones.py"),
	rule("unshare_zone", adminOrMember, "shared_zones.py"),
	rule("create_zone_import", adminOrMember, "zone_import.py"),
	rule("find_zone_imports", adminOrReader, "zone_import.py"),
	rule("get_zone_import", adminOrReader, "zone_import.py"),
	rule("delete_zone_import", adminOrMember, "zone_import.py"),
	rule("zone_export", adminOrMember, "zone_export.py"),
	rule("create_zone_export", adminOrMember, "zone_export.py"),
	rule("find_zone_exports", adminOrReader, "zone_export.py"),
	rule("get_zone_export", adminOrReader, "zone_export.py"),
	rule("delete_zone_export", adminOrMember, "zone_export.py"),
	rule("create_tld", admin, "tld.py"),
	rule("find_tlds", admin, "tld.py"),
	rule("get_tld", admin, "tld.py"),
	rule("update_tld", admin, "tld.py"),
	rule("delete_tld", admin, "tld.py"),
	rule("create_blacklist", admin, "blacklist.py"),
	rule("find_blacklists", admin, "blacklist.py"),
	rule("get_blacklist", admin, "blacklist.py"),
	rule("update_blacklist", admin, "blacklist.py"),
	rule("delete_blacklist", admin, "blacklist.py"),
	rule("use_blacklisted_zone", admin, "blacklist.py"),
	rule("create_tsigkey", admin, "tsigkey.py"),
	rule("find_tsigkeys", admin, "tsigkey.py"),
	rule("get_tsigkey", admin, "tsigkey.py"),
	rule("update_tsigkey", admin, "tsigkey.py"),
	rule("delete_tsigkey", admin, "tsigkey.py"),
}
