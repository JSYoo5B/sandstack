package image

var imageImplementationProperties = map[string]bool{
	"base": true, "helper": true, "member": true, "image_id": true, "extra_properties": true,
	"delete": true, "deactivate": true, "reactivate": true, "set_data": true, "get_data": true,
}

type imagePatchPermissionError struct {
	name   string
	reason string
}

func (e *imagePatchPermissionError) Error() string {
	return "Attribute '" + e.name + "' is " + e.reason + "."
}
