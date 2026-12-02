package sandbox_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/sandbox"
)

func TestJournalWrapsInRecordingOrderAndReturnsDetachedRecords(t *testing.T) {
	journal := sandbox.NewRequestJournal(3)
	assert.Equal(t, []sandbox.RequestRecord{}, journal.Records())

	journal.Record("GET", "/service/items", 200, "request-1")
	assert.Equal(t, []sandbox.RequestRecord{
		{Sequence: 1, Method: "GET", Route: "/service/items", Status: 200, RequestID: "request-1"},
	}, journal.Records())
	journal.Record("GET", "/service/items/{id}", 200, "request-2")
	journal.Record("GET", "/service/items/{id}", 404, "request-3")
	journal.Record("POST", "/service/items", 201, "request-4")
	journal.Record("GET", "/service/items", 200, "")

	expected := []sandbox.RequestRecord{
		{Sequence: 3, Method: "GET", Route: "/service/items/{id}", Status: 404, RequestID: "request-3"},
		{Sequence: 4, Method: "POST", Route: "/service/items", Status: 201, RequestID: "request-4"},
		{Sequence: 5, Method: "GET", Route: "/service/items", Status: 200},
	}
	snapshot := journal.Records()
	require.Len(t, snapshot, len(expected))
	assert.Equal(t, expected, snapshot)

	snapshot[0].Route = "/changed"
	snapshot[0].RequestID = "changed-request"
	assert.Equal(t, expected, journal.Records())
}

func TestJournalResetClearsRecordsAndSequence(t *testing.T) {
	journal := sandbox.NewRequestJournal(1)
	journal.Record("GET", "/service/items", 200, "old-request-1")
	journal.Record("GET", "/service/items/{id}", 404, "old-request-2")
	journal.Reset()
	journal.Reset()

	assert.Equal(t, []sandbox.RequestRecord{}, journal.Records())
	journal.Record("POST", "/service/items", 201, "new-request")
	assert.Equal(t, []sandbox.RequestRecord{
		{Sequence: 1, Method: "POST", Route: "/service/items", Status: 201, RequestID: "new-request"},
	}, journal.Records())
}

func TestJournalWithNonpositiveCapacityStaysEmpty(t *testing.T) {
	journal := sandbox.NewRequestJournal(0)
	journal.Record("GET", "/service/items", 200, "ignored-request")
	journal.Reset()

	assert.Equal(t, []sandbox.RequestRecord{}, journal.Records())
}

func TestJournalRecordsConcurrentCompletions(t *testing.T) {
	const capacity, attempts = 4, 20
	journal := sandbox.NewRequestJournal(capacity)

	var wait sync.WaitGroup
	for attempt := range attempts {
		wait.Go(func() {
			journal.Record("GET", "/service/items", 200, fmt.Sprintf("request-%d", attempt))
			assert.LessOrEqual(t, len(journal.Records()), capacity)
		})
	}
	wait.Wait()

	records := journal.Records()
	require.Len(t, records, capacity)
	seen := make(map[string]struct{}, capacity)
	for i, record := range records {
		assert.Equal(t, uint64(attempts-capacity+i+1), record.Sequence)
		assert.Regexp(t, `^request-[0-9]+$`, record.RequestID)
		_, duplicate := seen[record.RequestID]
		assert.False(t, duplicate)
		seen[record.RequestID] = struct{}{}
	}
}
