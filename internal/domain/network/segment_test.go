package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestLowestFreeSegmentationID(t *testing.T) {
	for _, test := range []struct {
		name  string
		used  map[int]struct{}
		id    int
		found bool
	}{
		{name: "empty", used: nil, id: 3, found: true},
		{name: "gap", used: map[int]struct{}{3: {}, 5: {}}, id: 4, found: true},
		{name: "outside range", used: map[int]struct{}{1: {}, 9: {}}, id: 3, found: true},
		{name: "exhausted", used: map[int]struct{}{3: {}, 4: {}, 5: {}}, id: 0, found: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			id, found := domain.LowestFreeSegmentationID(test.used, 3, 5)

			assert.Equal(t, test.id, id)
			assert.Equal(t, test.found, found)
		})
	}
}
