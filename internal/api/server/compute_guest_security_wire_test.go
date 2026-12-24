package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const guestAcceleratorRefusal = "Feature not supported with instances that have accelerators."

func (f flavorConstraintFixture) adminAct(t *testing.T, serverID, body string) (int, http.Header, []byte) {
	t.Helper()
	return computeVersionCall(t, f.instance, f.admin, "2.34", http.MethodPost, "/servers/"+serverID+"/action", body)
}

func (f flavorConstraintFixture) create(t *testing.T, flavorID, imageID string) (int, http.Header, []byte) {
	t.Helper()
	return computeVersionCall(t, f.instance, f.token, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"`+flavorID+`","imageRef":"`+imageID+`"}}`)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1397-L1546
func TestNovaMemoryEncryptionConstraintsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	encrypted := func(model string) specs {
		return specs{"hw:mem_encryption": "yes", "hw:mem_encryption_model": model}
	}
	for i, test := range []struct {
		name          string
		flavor, image specs
		message       string // %[1]s is the flavor's name and %[2]s the image's ID.
	}{
		{"flavor without firmware", specs{"hw:mem_encryption": "yes"}, nil,
			"Memory encryption is requested by hw:mem_encryption extra spec in %[1]s flavor but the image metadata " +
				"doesn't have the 'hw_firmware_type' property set to 'uefi'"},
		{"both without firmware", specs{"hw:mem_encryption": "yes"}, specs{"hw_mem_encryption": "true"},
			"Memory encryption is requested by hw:mem_encryption extra spec in %[1]s flavor and hw_mem_encryption " +
				"property of image %[2]s but the image metadata doesn't have the 'hw_firmware_type' property set " +
				"to 'uefi'"},
		{"conflict", specs{"hw:mem_encryption": "yes"}, specs{"hw_mem_encryption": "false"},
			"Flavor %[1]s has hw:mem_encryption extra spec explicitly set to yes, conflicting with image sev which " +
				"has hw_mem_encryption property explicitly set to False"},
		{"model conflict", encrypted("amd-sev"), specs{"hw_mem_encryption_model": "amd-sev-es"},
			"Flavor %[1]s has hw:mem_encryption_model extra spec explicitly set to amd-sev, conflicting with image " +
				"sev which has hw_mem_encryption_model property explicitly set to amd-sev-es"},
		{"machine type", specs{"hw:mem_encryption": "yes"},
			specs{"hw_firmware_type": "uefi", "hw_machine_type": "pc"},
			"Machine type 'pc' is not compatible with image sev (%[2]s): q35 type is required for amd-sev to work"},
		{"stateful firmware", encrypted("amd-sev-snp"), specs{"hw_firmware_type": "uefi"},
			"The amd-sev-snp memory encryption model requires stateless firmware but the image metadata doesn't " +
				"have the 'hw_firmware_stateless' property set to True"},
		{"video device", encrypted("intel-tdx"), specs{"hw_firmware_type": "uefi", "hw_firmware_stateless": "true"},
			"The intel-tdx memory encryption model is incompatible with an attached video device. Set the " +
				"'hw_video_model' image property to 'none' to disable it"},
	} {
		t.Run(test.name, func(t *testing.T) {
			flavorID := fmt.Sprintf("sev-%d", i)
			fixture.flavor(t, flavorID, test.flavor)
			imageID := fixture.image(t, "sev", test.image)

			status, headers, body := fixture.create(t, flavorID, imageID)

			expected := strings.NewReplacer("%[1]s", flavorID+"-name", "%[2]s", imageID).Replace(test.message)
			requireNovaMessage(t, http.StatusBadRequest, "badRequest", expected, status, headers, body)
		})
	}

	t.Run("unknown model", func(t *testing.T) {
		fixture.flavor(t, "sev-unknown", encrypted("sgx"))

		status, _, body := fixture.boot(t, "sev-unknown")

		require.Equal(t, http.StatusInternalServerError, status, "%s", body)
		assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'nova.exception.Invalid'>")
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L255-L299
func TestNovaMemoryEncryptedServerWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	fixture.flavor(t, "sev", specs{"hw:mem_encryption": "true"})
	fixture.flavor(t, "sgx", specs{"hw:mem_encryption": "true", "hw:mem_encryption_model": "sgx"})
	uefi := fixture.image(t, "uefi", specs{"hw_firmware_type": "uefi", "hw_machine_type": "pc-q35-8.0"})
	bios := fixture.image(t, "bios", nil)
	encrypted := fixture.bootImage(t, "sev", uefi)
	plain := fixture.bootImage(t, "plain", bios)
	const missing = "Memory encryption is requested by hw:mem_encryption extra spec in sev-name flavor but the " +
		"image metadata doesn't have the 'hw_firmware_type' property set to 'uefi'"

	status, headers, body := fixture.act(t, encrypted, `{"rebuild":{"imageRef":"`+bios+`"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", missing, status, headers, body)

	status, headers, body = fixture.act(t, plain, `{"resize":{"flavorRef":"sev"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", missing, status, headers, body)

	status, headers, body = fixture.act(t, plain, `{"resize":{"flavorRef":"sgx"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid instance image.", status, headers, body)

	status, _, body = fixture.act(t, encrypted, `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	refusal := func(operation string) string {
		return "Operation '" + operation + "' not supported for mem encryption enabled instance (" + encrypted + ")."
	}

	status, headers, body = fixture.act(t, encrypted, `{"suspend":null}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", refusal("suspend"), status, headers, body)

	status, headers, body = fixture.adminAct(t, encrypted, `{"os-migrateLive":{"host":null,"block_migration":"auto"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", refusal("live-migration"), status, headers, body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L276-L318
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4393-L4425
func TestNovaTPMServerWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "tpm", specs{"hw:tpm_version": "2.0"})
	fixture.flavor(t, "tpm-host", specs{"hw:tpm_version": "2.0", "hw:tpm_secret_security": "host"})
	fixture.flavor(t, "tpm-deployment", specs{"hw:tpm_version": "2.0", "hw:tpm_secret_security": "deployment"})
	image := fixture.image(t, "plain", nil)
	const liveMigrate = `{"os-migrateLive":{"host":null,"block_migration":"auto"}}`
	byImage := fixture.bootImage(t, "1", fixture.image(t, "tpm", specs{"hw_tpm_version": "2.0"}))
	server := fixture.bootImage(t, "tpm", image)
	status, _, body := fixture.act(t, server, `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, test := range []struct{ operation, body string }{
		{"rebuild", `{"rebuild":{"imageRef":"` + image + `"}}`},
		{"shelve", `{"shelve":null}`},
		{"rescue", `{"rescue":null}`},
		{"evacuate", `{"evacuate":{}}`},
		{"live-migration", liveMigrate},
	} {
		t.Run(test.operation, func(t *testing.T) {
			for _, serverID := range []string{server, byImage} {
				status, headers, body := fixture.adminAct(t, serverID, test.body)

				requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Operation '"+test.operation+
					"' not supported for vTPM-enabled instance ("+serverID+").", status, headers, body)
			}
		})
	}

	t.Run("secret kept by the host", func(t *testing.T) {
		hosted := fixture.bootImage(t, "tpm-host", image)

		status, headers, body := fixture.act(t, hosted, `{"resize":{"flavorRef":"tpm-deployment"}}`)
		requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Resize between 'deployment' TPM secret security "+
			"and other TPM secret security modes is not supported.", status, headers, body)

		status, _, body = fixture.adminAct(t, hosted, liveMigrate)
		assert.Equal(t, http.StatusAccepted, status, "%s", body)

		status, _, body = fixture.act(t, hosted, `{"resize":{"flavorRef":"tpm"}}`)
		assert.Equal(t, http.StatusAccepted, status, "%s", body)
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L376-L396
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4486-L4491
func TestNovaAcceleratorRefusalsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	fixture.flavor(t, "gpu", specs{"accel:device_profile": "gpu"})
	image := fixture.image(t, "plain", nil)
	accelerated := fixture.bootImage(t, "gpu", image)
	plain := fixture.bootImage(t, "plain", image)

	for _, test := range []struct{ name, server, body string }{
		{"resize to the flavor", plain, `{"resize":{"flavorRef":"gpu"}}`},
		{"resize", accelerated, `{"resize":{"flavorRef":"plain"}}`},
		{"suspend", accelerated, `{"suspend":null}`},
		{"migrate", accelerated, `{"migrate":null}`},
		{"live migrate", accelerated, `{"os-migrateLive":{"host":null,"block_migration":"auto"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := fixture.adminAct(t, test.server, test.body)

			requireNovaMessage(t, http.StatusBadRequest, "badRequest", guestAcceleratorRefusal, status, headers, body)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L3094-L3161
func TestNovaEphemeralEncryptionConstraintsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "eph", specs{"hw:ephemeral_encryption": "yes", "hw:ephemeral_encryption_format": "luks"})
	fixture.flavor(t, "eph-unknown", specs{"hw:ephemeral_encryption": "yes", "hw:ephemeral_encryption_format": "aes"})
	fixture.flavor(t, "eph-unused", specs{"hw:ephemeral_encryption_format": "aes"})

	image := fixture.image(t, "disk", specs{"hw_ephemeral_encryption": "false"})
	status, headers, body := fixture.create(t, "eph", image)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Flavor eph-name has hw:ephemeral_encryption extra "+
		"spec explicitly set to yes, conflicting with image disk which has hw_eph_encryption property explicitly "+
		"set to False", status, headers, body)

	image = fixture.image(t, "disk", specs{"hw_ephemeral_encryption_format": "plain"})
	status, headers, body = fixture.create(t, "eph", image)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Flavor eph-name has hw:ephemeral_encryption_format "+
		"extra spec explicitly set to luks, conflicting with image disk which has hw_ephemeral_encryption_format "+
		"explicitly set to plain.", status, headers, body)

	status, _, body = fixture.boot(t, "eph-unknown")
	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'nova.exception.Invalid'>")

	status, _, body = fixture.boot(t, "eph-unused")
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}
