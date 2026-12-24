package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func externalEventService(t *testing.T, placed bool) (*app.Service, domain.Server, time.Time) {
	t.Helper()
	start := time.Date(2026, time.December, 20, 1, 2, 3, 0, time.UTC)
	seed := domain.Server{
		ID: "server", ProjectID: "project", UserID: "owner", Name: "fixture",
		CreatedAt: start, UpdatedAt: start, State: domain.StatusActive, Placed: placed,
	}
	return app.New(seed, func() time.Time { return start.Add(time.Minute) }, nil), seed, start
}

func TestDeliverExternalEventsClassifiesEachEvent(t *testing.T) {
	service, seed, _ := externalEventService(t, true)
	on := app.PowerUpdateOn
	request := app.ActionRequest{ProjectID: "service-project", UserID: "neutron", RequestID: "req-events"}

	foreign := service.DeliverExternalEvents(request, []app.ExternalEvent{
		{ServerID: seed.ID, Name: "network-changed"},
	})
	request.Admin = true
	outcomes := service.DeliverExternalEvents(request, []app.ExternalEvent{
		{ServerID: "missing", Name: "network-changed"},
		{ServerID: seed.ID, Name: app.EventPowerUpdate},
		{ServerID: seed.ID, Name: app.EventVolumeExtended},
		{ServerID: seed.ID, Name: app.EventAcceleratorRequestBound},
		{ServerID: seed.ID, Name: "network-vif-plugged"},
		{ServerID: seed.ID, Name: app.EventPowerUpdate, Tag: &on},
	})

	assert.Equal(t, []app.ExternalEventOutcome{app.ExternalEventServerNotFound}, foreign)
	assert.Equal(t, []app.ExternalEventOutcome{
		app.ExternalEventServerNotFound,
		app.ExternalEventTagMissing,
		app.ExternalEventTagMissing,
		app.ExternalEventTagMissing,
		app.ExternalEventAccepted,
		app.ExternalEventAccepted,
	}, outcomes)
}

func TestDeliverExternalEventsRefusesUnplacedServers(t *testing.T) {
	service, seed, _ := externalEventService(t, false)
	request := app.ActionRequest{ProjectID: seed.ProjectID, UserID: "neutron"}

	outcomes := service.DeliverExternalEvents(request, []app.ExternalEvent{
		{ServerID: seed.ID, Name: "network-changed"},
	})

	assert.Equal(t, []app.ExternalEventOutcome{app.ExternalEventServerUnplaced}, outcomes)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3950-L3985
func TestDeliverExternalEventsRecordsStartedActions(t *testing.T) {
	service, seed, start := externalEventService(t, true)
	before, err := service.ListActions(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	tag := func(value string) *string { return &value }
	request := app.ActionRequest{
		ProjectID: "service-project", UserID: "nova", RequestID: "req-events", Admin: true,
	}

	outcomes := service.DeliverExternalEvents(request, []app.ExternalEvent{
		{ServerID: seed.ID, Name: app.EventVolumeExtended, Tag: tag("volume")},
		{ServerID: seed.ID, Name: app.EventPowerUpdate, Tag: tag(app.PowerUpdateOff)},
		{ServerID: seed.ID, Name: app.EventPowerUpdate, Tag: tag("REBOOT")},
		{ServerID: seed.ID, Name: "network-changed", Tag: tag("port")},
		{ServerID: seed.ID, Name: app.EventPowerUpdate, Tag: tag(app.PowerUpdateOn)},
	})

	require.Len(t, outcomes, 5)
	for _, outcome := range outcomes {
		assert.Equal(t, app.ExternalEventAccepted, outcome)
	}
	actions, err := service.ListActions(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	recorded := func(name string, events ...domain.ActionEvent) domain.Action {
		return domain.Action{
			Name: name, ServerID: seed.ID, RequestID: "req-events", ProjectID: "service-project", UserID: "nova",
			StartTime: start.Add(time.Minute), Events: events,
		}
	}
	assert.Equal(t, append([]domain.Action{
		recorded(domain.ActionStart,
			domain.ActionEvent{Name: "compute_extend_volume"},
			domain.ActionEvent{Name: "compute_power_update"},
			domain.ActionEvent{Name: "compute_power_update"}),
		recorded(domain.ActionStop),
		recorded(domain.ActionExtendVolume),
	}, before...), actions)
	current, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusActive, current.State)
}
