package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The shapes follow Glance's serializers; its API samples omit or keep stale keys.
// https://github.com/openstack/glance/tree/6e785614000210615a12a50abf5b4879d06efd5c/api-ref/source/v2/samples
func TestGlanceResponseShapes(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const get, post, put = http.MethodGet, http.MethodPost, http.MethodPut
	const namespaces = "/v2/metadefs/namespaces"
	const sample = namespaces + "/OS::Compute::Libvirt"
	names := []string{"{member}", tokenProjectID(t, authenticate(t, instance))}
	for _, step := range []shapeStep{
		{
			method: post, path: "/v2/images", status: 201, save: "image",
			body: `{"name":"Ubuntu","container_format":"bare","disk_format":"raw","os_distro":"ubuntu"}`,
			want: "{checksum:null container_format created_at disk_format file id min_disk:number " +
				"min_ram:number name os_distro os_hash_algo:null os_hash_value:null os_hidden:bool owner " +
				"protected:bool schema self size:null status tags:[] updated_at virtual_size:null " +
				"visibility}",
		},
		{
			method: get, path: "/v2/images", status: 200,
			want: "{first images:[{checksum:null container_format created_at disk_format file id " +
				"min_disk:number min_ram:number name os_distro os_hash_algo:null os_hash_value:null " +
				"os_hidden:bool owner protected:bool schema self size:null status tags:[] updated_at " +
				"virtual_size:null visibility}] schema}",
		},
		{
			method: post, path: "/v2/images/{image}/members", status: 200,
			body: `{"member":"{member}"}`,
			want: "{created_at image_id member_id schema status updated_at}",
		},
		{
			method: get, path: "/v2/images/{image}/members", status: 200,
			want: "{members:[{created_at image_id member_id schema status updated_at}] schema}",
		},
		{
			method: put, path: "/v2/images/{image}/stage", status: 204,
			body: "payload",
		},
		{
			method: post, path: "/v2/images/{image}/import", status: 202,
			body: `{"method":{"name":"glance-direct"}}`,
		},
		{
			method: get, path: "/v2/images/{image}/tasks", status: 200,
			want: "{tasks:[{created_at deleted:bool deleted_at:null expires_at id image_id " +
				"input:{backend:[null] image_id import_req:{method:{name}}} message owner request_id " +
				"result:{image_id} status type updated_at user_id}]}",
		},
		{
			method: get, path: "/v2/images/{image}", status: 200,
			want: "{checksum container_format created_at disk_format file id min_disk:number " +
				"min_ram:number name os_distro os_glance_failed_import os_glance_importing_to_stores " +
				"os_hash_algo os_hash_value os_hidden:bool owner protected:bool schema self size:number " +
				"status tags:[] updated_at virtual_size:number visibility}",
		},
		{
			method: get, path: "/v2/images/{image}/locations", status: 200,
			want: "[{metadata:{} url}]",
		},
		{
			method: get, path: "/v2/info/import", status: 200,
			want: "{import-methods:{description type value:[string]}}",
		},
		{
			method: get, path: "/v2/info/import/detail", status: 200,
			want: "{import-methods:{description type value:[string]} plugins:[]}",
		},
		{
			method: get, path: "/v2/info/usage", status: 200,
			want: "{usage:{}}",
		},
		{
			method: post, path: namespaces, status: 201,
			body: `{"namespace":"OS::Compute::Libvirt",` +
				`"display_name":"libvirt","description":"driver options","visibility":"public","protected":false,` +
				`"resource_type_associations":[{"name":"OS::Glance::Image","prefix":"hw_"}],` +
				`"properties":{"boot_menu":{"title":"Boot Menu","description":"menu","type":"string","enum":["true"]}},` +
				`"objects":[{"name":"CPU","description":"limits",` +
				`"properties":{"quota":{"title":"Quota","type":"integer","minimum":1}}}],` +
				`"tags":[{"name":"sample"}]}`,
			want: "{created_at description display_name namespace objects:[{description name " +
				"properties:{quota:{minimum:number title type}}}] owner " +
				"properties:{boot_menu:{description enum:[string] title type}} protected:bool " +
				"resource_type_associations:[{name prefix}] schema self tags:[{name}] updated_at " +
				"visibility}",
		},
		{
			method: post, path: namespaces, status: 201,
			body: `{"namespace":"Simple"}`,
			want: "{created_at namespace owner protected:bool schema self updated_at visibility}",
		},
		{
			method: get, path: sample + "?resource_type=OS::Glance::Image", status: 200,
			want: "{created_at description display_name namespace objects:[{created_at description name " +
				"properties:{hw_quota:{minimum:number title type}} required:[] schema self updated_at}] " +
				"owner properties:{hw_boot_menu:{description enum:[string] title type}} protected:bool " +
				"resource_type_associations:[{created_at name prefix updated_at}] schema self " +
				"tags:[{name}] updated_at visibility}",
		},
		{
			method: get, path: namespaces + "?sort_dir=asc&limit=1", status: 200,
			want: "{first namespaces:[{created_at description display_name namespace owner protected:bool " +
				"resource_type_associations:[{created_at name prefix updated_at}] schema self updated_at " +
				"visibility}] next schema}",
		},
		{
			method: put, path: sample, status: 200,
			body: `{"namespace":"OS::Compute::Libvirt","display_name":"renamed","visibility":"public"}`,
			want: "{created_at display_name namespace owner protected:bool schema self updated_at " +
				"visibility}",
		},
		{
			method: post, path: sample + "/objects", status: 201,
			body: `{"name":"Limits","description":"limits","required":[],` +
				`"properties":{"shares":{"title":"Shares","description":"weight","type":"integer"}}}`,
			want: "{created_at description name properties:{shares:{description title type}} required:[] " +
				"schema self updated_at}",
		},
		{
			method: get, path: sample + "/objects", status: 200,
			want: "{objects:[{created_at description name properties:{quota:{minimum:number title type}} " +
				"required:[] schema self updated_at}] schema}",
		},
		{
			method: post, path: sample + "/properties", status: 201,
			body: `{"name":"machine","title":"Machine","description":"type",` +
				`"type":"string","enum":["pc"]}`,
			want: "{description enum:[string] name title type}",
		},
		{
			method: get, path: sample + "/properties", status: 200,
			want: "{properties:{boot_menu:{description enum:[string] title type} machine:{description " +
				"enum:[string] name title type}}}",
		},
		{
			method: post, path: sample + "/resource_types", status: 201,
			body: `{"name":"OS::Cinder::Volume","prefix":"hw_","properties_target":"image"}`,
			want: "{created_at name prefix properties_target updated_at}",
		},
		{
			method: get, path: sample + "/resource_types", status: 200,
			want: "{resource_type_associations:[{created_at name prefix updated_at}]}",
		},
		{
			method: get, path: "/v2/metadefs/resource_types", status: 200,
			want: "{resource_types:[{created_at name updated_at}]}",
		},
		{
			method: post, path: sample + "/tags/added", status: 201,
			want: "{created_at name updated_at}",
		},
		{
			method: put, path: sample + "/tags/added", status: 200,
			body: `{"name":"new"}`,
			want: "{created_at name updated_at}",
		},
		{
			method: post, path: sample + "/tags", status: 201,
			body: `{"tags":[{"name":"sample-tag1"},{"name":"sample-tag2"}]}`,
			want: "{tags:[{name}]}",
		},
	} {
		fill := strings.NewReplacer(names...).Replace
		headers := map[string]string{"X-Auth-Token": admin}
		if strings.HasSuffix(step.path, "/stage") {
			headers["Content-Type"] = "application/octet-stream"
		}
		status, _, data := request(t, instance, step.method, imagePath+fill(step.path), fill(step.body), headers)
		require.Equal(t, step.status, status, "%s %s: %s", step.method, step.path, data)
		if step.want == "" {
			assert.Empty(t, data, "%s %s", step.method, step.path)
			continue
		}
		var body any
		require.NoError(t, json.Unmarshal(data, &body), "%s", data)
		if step.save != "" {
			names = append(names, "{"+step.save+"}", body.(map[string]any)["id"].(string))
		}
		assert.Equal(t, step.want, wireShape(body), "%s %s", step.method, step.path)
	}
}
