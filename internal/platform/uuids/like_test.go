package uuids_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

func TestIsLikeAcceptsOsloUUIDForms(t *testing.T) {
	for _, test := range []struct {
		value string
		want  bool
	}{
		{"5f1d9e1c-0f3b-4f43-9a55-2b6f3f4b8d21", true},
		{"5F1D9E1C0F3B4F439A552B6F3F4B8D21", true},
		{"{5f1d9e1c-0f3b-4f43-9a55-2b6f3f4b8d21}", true},
		{"urn:uuid:5f1d9e1c-0f3b-4f43-9a55-2b6f3f4b8d21", true},
		{"default_cgsnapshot_type", false},
		{"5f1d9e1c-0f3b-4f43-9a55-2b6f3f4b8d2", false},
		{"5f1d9e1c-0f3b-4f43-9a55-2b6f3f4b8d2g", false},
		{"", false},
	} {
		t.Run(test.value, func(t *testing.T) {
			assert.Equal(t, test.want, uuids.IsLike(test.value))
		})
	}
}
