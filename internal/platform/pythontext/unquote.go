package pythontext

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// UnquotePlus is Python's urllib.parse.unquote_plus. It keeps an escape that is
// not two hexadecimal digits.
func UnquotePlus(text string) string {
	text = strings.ReplaceAll(text, "+", " ")
	var decoded strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if octet, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil {
				decoded.WriteByte(byte(octet))
				i += 2
				continue
			}
		}
		decoded.WriteByte(text[i])
	}
	return strings.ToValidUTF8(decoded.String(), "\uFFFD")
}

// UTF8Error is the message of the UnicodeDecodeError that Python raises for a
// text, or an empty string for valid UTF-8.
func UTF8Error(text string) string {
	for start, char := range text {
		if char != utf8.RuneError || strings.HasPrefix(text[start:], "\uFFFD") {
			continue
		}
		rest := text[start:]
		length, reason := 1, "invalid continuation byte"
		if !utf8.FullRuneInString(rest) {
			length, reason = len(rest), "unexpected end of data"
		} else if rest[0] < 0xC2 || rest[0] > 0xF4 {
			reason = "invalid start byte"
		} else {
			for !utf8.FullRuneInString(rest[:length+1]) {
				length++
			}
		}
		if length == 1 {
			return fmt.Sprintf("'utf-8' codec can't decode byte 0x%02x in position %d: %s", rest[0], start, reason)
		}
		return fmt.Sprintf("'utf-8' codec can't decode bytes in position %d-%d: %s", start, start+length-1, reason)
	}
	return ""
}
