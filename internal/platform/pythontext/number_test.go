package pythontext

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFloatRepr(t *testing.T) {
	for value, expected := range map[float64]string{
		0: "0.0", 1.5: "1.5", 1e16: "1e+16", 1e15: "1000000000000000.0",
		1e-5: "1e-05", 0.0001: "0.0001", -2.5e100: "-2.5e+100", math.Inf(-1): "-inf",
	} {
		assert.Equal(t, expected, FloatRepr(value))
	}
}

func TestNumberRepr(t *testing.T) {
	for number, expected := range map[json.Number]string{
		"-0": "-0", "12": "12", "1E2": "100.0", "1e400": "1e400",
	} {
		assert.Equal(t, expected, NumberRepr(number))
	}
}

func TestQuote(t *testing.T) {
	for value, expected := range map[string]string{
		"a": `'a'`, "a'b": `"a'b"`, `a'"b`: `'a\'"b'`, "a\n\\\x00": "'a\\n\\\\\x00'",
	} {
		assert.Equal(t, expected, Quote(value))
	}
}
