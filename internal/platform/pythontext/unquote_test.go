package pythontext

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnquotePlusKeepsMalformedEscapes(t *testing.T) {
	for text, expected := range map[string]string{
		"a+b%2B": "a b+", "%my%name%": "%my%name%", "%41%zz%2": "A%zz%2", "%88": "\uFFFD",
	} {
		assert.Equal(t, expected, UnquotePlus(text), text)
	}
}

func TestUTF8ErrorNamesTheFirstUndecodableBytes(t *testing.T) {
	for text, expected := range map[string]string{
		"":             "",
		"é\uFFFD":      "",
		"\x88":         "'utf-8' codec can't decode byte 0x88 in position 0: invalid start byte",
		"é\xffx":       "'utf-8' codec can't decode byte 0xff in position 2: invalid start byte",
		"a\xc3b":       "'utf-8' codec can't decode byte 0xc3 in position 1: invalid continuation byte",
		"a\xc3":        "'utf-8' codec can't decode byte 0xc3 in position 1: unexpected end of data",
		"\xe2\x82":     "'utf-8' codec can't decode bytes in position 0-1: unexpected end of data",
		"\xe2\x82abcd": "'utf-8' codec can't decode bytes in position 0-1: invalid continuation byte",
	} {
		assert.Equal(t, expected, UTF8Error(text), "%q", text)
	}
}
