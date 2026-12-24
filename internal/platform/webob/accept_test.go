package webob

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBestMatch(t *testing.T) {
	const document, home = "application/json", "application/json-home"

	for accept, want := range map[string]string{
		"":                                       "",
		"text/html":                              "",
		"*/*":                                    document,
		home:                                     home,
		home + ", " + document:                   document,
		home + ", */*":                           home,
		"application/*, " + home:                 home,
		document + ";q=0.5, " + home:             home,
		home + ";q=0, " + document:               document,
		home + ";q=0.2, " + document + ";q=0.1":  home,
		"application/*;q=0.9, " + home + ";q=.5": document,
	} {
		assert.Equal(t, want, BestMatch(accept, document, home), accept)
	}
}
