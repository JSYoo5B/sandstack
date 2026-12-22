package compute

import domain "github.com/JSYoo5B/sandstack/internal/domain/compute"

// configDriveValue is the string Nova stores in the config_drive column.
func configDriveValue(server domain.Server) string {
	if server.ConfigDrive {
		return "True"
	}
	return ""
}

// applyImageConfigDrive records the config drive an image requires once the
// server is built from it.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/configdrive.py#L156-L181
func applyImageConfigDrive(server *domain.Server) {
	if server.ImageMeta != nil && server.ImageMeta.Properties["img_config_drive"] == "mandatory" {
		server.ConfigDrive = true
	}
}
