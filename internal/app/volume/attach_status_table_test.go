package volume_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	tableAttachmentID = "00000009-0000-4000-8000-000000000000"

	unchanged = "="
	refused   = "400"
	inUse     = "409"
	missing   = "404"

	bare     = "without attachment"
	attached = "with os-attach attachment"
	reserved = "with attachments API reservation"
)

var tableStates = []domain.State{
	"available", "creating", "managing", "error_managing", "error", "in-use", "attaching", "detaching",
	"reserved", "extending", "error_extending", "backing-up", "restoring", "restoring-backup",
	"error_restoring", "deleting", "error_deleting", "awaiting-transfer", "reverting", "downloading",
	"maintenance", "uploading", "retyping",
}

var (
	pendingStates = []domain.State{
		"creating", "extending", "backing-up", "restoring", "restoring-backup", "reverting", "downloading",
	}
	errorStates = []domain.State{
		"error", "error_managing", "error_extending", "error_restoring", "error_deleting",
	}
)

func outcomes(result string, states ...domain.State) map[domain.State]string {
	table := map[domain.State]string{}
	for _, state := range states {
		table[state] = result
	}
	return table
}

func merged(tables ...map[domain.State]string) map[domain.State]string {
	table := map[domain.State]string{}
	for _, part := range tables {
		for state, result := range part {
			table[state] = result
		}
	}
	return table
}

type statusRule struct {
	otherwise string
	states    map[domain.State]string
}

func statusRules(variant string, multiattach bool) map[string]statusRule {
	held := variant != bare
	settled := "available"
	if held {
		settled = "in-use"
	}
	detached := merged(outcomes(unchanged, "available"))
	if held {
		detached["uploading"] = unchanged
	}
	attachBlocked := append(slices.Clone(pendingStates), "maintenance")
	rules := map[string]statusRule{
		"os-reserve":         {refused, outcomes("attaching", "available")},
		"os-unreserve":       {unchanged, outcomes(settled, "attaching")},
		"os-begin_detaching": {refused, nil},
		"os-roll_detaching":  {unchanged, outcomes("in-use", "detaching")},
		"os-attach":          {"in-use", merged(outcomes(refused, attachBlocked...), outcomes(refused, "in-use"))},
		"os-detach":          {"available", merged(outcomes(refused, attachBlocked...), detached)},
		"os-force_detach":    {"available", merged(outcomes(refused, "maintenance"), detached)},
		"create":             {refused, outcomes("reserved", "available", "downloading")},
		"update":             {missing, nil},
		"complete":           {missing, nil},
		"delete":             {missing, nil},
	}
	if multiattach {
		rules["os-reserve"].states["in-use"] = "attaching"
		rules["os-attach"].states["in-use"] = unchanged
		rules["create"].states["in-use"] = "reserved"
	}
	if !held {
		return rules
	}
	blocked := merged(outcomes(refused, errorStates...), outcomes(unchanged, "attaching"))
	if variant == attached {
		rules["os-begin_detaching"] = statusRule{refused, outcomes("detaching", "in-use")}
		blocked = merged(blocked, outcomes(refused, pendingStates...))
	}
	for state, result := range blocked {
		if result == refused && slices.Contains(errorStates, state) {
			blocked[state] = inUse
		}
	}
	rules["update"] = statusRule{"attaching", blocked}
	rules["complete"] = statusRule{"in-use", outcomes(unchanged, "in-use")}
	rules["delete"] = statusRule{"available", detached}
	return rules
}

func runStatusAction(service *app.Service, action string) error {
	var err error
	switch action {
	case "os-reserve":
		err = service.Reserve("p", fixtureID)
	case "os-unreserve":
		err = service.Unreserve("p", fixtureID)
	case "os-begin_detaching":
		err = service.BeginDetaching("p", fixtureID)
	case "os-roll_detaching":
		err = service.RollDetaching("p", fixtureID)
	case "os-attach":
		_, err = service.LegacyAttach("p", fixtureID,
			app.AttachRequest{InstanceUUID: legacyInstanceID, Mode: app.AttachModeReadWrite})
	case "os-detach":
		err = service.LegacyDetach("p", fixtureID, "")
	case "os-force_detach":
		err = service.ForceDetachVolume("p", fixtureID, "")
	case "create":
		_, err = service.CreateAttachment("p",
			app.AttachmentCreateRequest{VolumeID: fixtureID, InstanceUUID: legacyInstanceID})
	case "update":
		host := "host"
		_, err = service.UpdateAttachment("p", tableAttachmentID, app.AttachmentConnector{Host: &host})
	case "complete":
		err = service.CompleteAttachment("p", tableAttachmentID)
	case "delete":
		_, err = service.DeleteAttachment("p", tableAttachmentID)
	}
	return err
}

func statusOutcome(err error, before, after domain.State) string {
	var compute app.ComputeAttachmentError
	var errorState app.AttachmentErrorStateError
	var notFound app.AttachmentNotFoundError
	switch {
	case errors.As(err, &compute), errors.As(err, &errorState) && errorState.Operation == "updated":
		return inUse
	case errors.As(err, &notFound):
		return missing
	case err != nil:
		return refused
	case before == after:
		return unchanged
	}
	return string(after)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L754-L905
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2416-L2712
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1402-L1570
func TestAttachActionsByVolumeStatus(t *testing.T) {
	now := time.Date(2026, time.December, 3, 9, 0, 0, 0, time.UTC)
	attachments := map[string][]domain.Attachment{
		attached: {{ID: tableAttachmentID, VolumeID: fixtureID, Legacy: true, Status: domain.AttachStatusAttached}},
		reserved: {{ID: tableAttachmentID, VolumeID: fixtureID, ServerID: "server", Managed: true,
			Status: domain.AttachStatusReserved}},
	}
	for _, multiattach := range []bool{false, true} {
		for _, variant := range []string{bare, attached, reserved} {
			for action, rule := range statusRules(variant, multiattach) {
				for _, state := range tableStates {
					name := fmt.Sprintf("multiattach=%t %s %s %s", multiattach, variant, action, state)
					seed := domain.Volume{ID: fixtureID, ProjectID: "p", State: state, Multiattach: multiattach,
						Attachments: slices.Clone(attachments[variant])}
					service := app.New(seed, func() time.Time { return now }, func() string { return createdID })
					service.Reset()

					err := runStatusAction(service, action)

					volume, getErr := service.Get("p", fixtureID)
					assert.NoError(t, getErr, name)
					expected, found := rule.states[state]
					if !found {
						expected = rule.otherwise
					}
					if expected == string(state) {
						expected = unchanged
					}
					assert.Equal(t, expected, statusOutcome(err, state, volume.State), name)
				}
			}
		}
	}
}
