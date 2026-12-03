package volume

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L51-L73
func TestMetadataDocumentMatchesPythonJSONDumps(t *testing.T) {
	for _, test := range []struct {
		name     string
		values   map[string]string
		document string
		etag     string
	}{
		{
			name:     "empty",
			values:   map[string]string{},
			document: `{"metadata": {}}`,
			etag:     "28ea041cc3f26b287319d2de3c107b50",
		},
		{
			name:     "sorted keys",
			values:   map[string]string{"team/owner": "storage", "stage": "draft"},
			document: `{"metadata": {"stage": "draft", "team/owner": "storage"}}`,
			etag:     "442391d13b2936d0143c87120b8f20b9",
		},
		{
			name:   "ascii escapes",
			values: map[string]string{"b": "\u00e9\u2028<&>/\"\\\n\t\x01\x7f\U0001F600", "a": "x"},
			document: `{"metadata": {"a": "x", ` +
				`"b": "\u00e9\u2028<&>/\"\\\n\t\u0001\u007f\ud83d\ude00"}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := metadataDocument(test.values)

			assert.Equal(t, test.document, string(document))
			if test.etag != "" {
				assert.Equal(t, test.etag, metadataEntityTag(document))
			}
		})
	}
}

// https://github.com/Pylons/webob/blob/1.8.11/src/webob/etag.py#L17-L113
// https://github.com/Pylons/webob/blob/1.8.11/src/webob/descriptors.py#L213
func TestIfMatchTagsFollowWebOb(t *testing.T) {
	for _, test := range []struct {
		header string
		tags   []string
	}{
		{header: `abc`, tags: []string{"abc"}},
		{header: `"abc"`, tags: []string{"abc"}},
		{header: `W/"abc"`, tags: []string{}},
		{header: `"abc", "def"`, tags: []string{"abc", "def"}},
		{header: `"abc","def"`, tags: []string{"abc"}},
		{header: `W/"abc", "def"`, tags: []string{"def"}},
	} {
		t.Run(test.header, func(t *testing.T) {
			tags := ifMatchTags(test.header)

			assert.Equal(t, test.tags, tags)
		})
	}
}
