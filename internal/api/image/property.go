package image

// imageImplementationAttributes are the names Glance's image proxy already has.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/domain/proxy.py#L169-L212
var imageImplementationAttributes = map[string]bool{
	"base": true, "helper": true, "member": true, "image_id": true, "extra_properties": true,
	"delete": true, "deactivate": true, "reactivate": true, "set_data": true, "get_data": true,
	"repo": true, "context": true, "notifier": true, "__class__": true, "__dict__": true,
}

type imagePatchPermissionError struct {
	name   string
	reason string
}

func (e *imagePatchPermissionError) Error() string {
	return "Attribute '" + e.name + "' is " + e.reason + "."
}
