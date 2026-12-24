package dns

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	maxGenerateWidth = 127
	// maxGenerated bounds the steps of all directives of a file, because the
	// service is locked while it reads one. Designate has no limit before the
	// quotas.
	maxGenerated = 10000
)

var generateModifier = regexp.MustCompile(`^\{([+-]?\d+)(?:,(\d+)(?:,([doxXnN]))?)?\}`)

// generate adds the records of a $GENERATE directive. dnspython takes a
// single word as the data, so a type with several fields always fails.
//
// https://github.com/rthalley/dnspython/blob/v2.9.2/dns/zonefile.py#L377
func (f *zoneFile) generate(tokens []fileToken) error {
	if !f.originKnown {
		return errUnknownOrigin
	}
	if len(tokens) < 4 {
		return errMalformed
	}
	for _, token := range tokens[1:4] {
		if token.quoted {
			return errMalformed
		}
	}
	start, stop, step, ok := readRange(tokens[0].text)
	if !ok {
		return errMalformed
	}
	f.generated += (stop-start)/step + 1
	if f.generated > maxGenerated {
		return errMalformed
	}
	owner, tokens := tokens[1].text, tokens[2:]
	ttl := f.implicitTTL()
	if stated, ok := readFileTTL(tokens[0].text); ok {
		ttl, f.lastTTL = &stated, &stated
		tokens = tokens[1:]
	}
	if len(tokens) > 0 && !tokens[0].quoted && strings.EqualFold(tokens[0].text, "IN") {
		tokens = tokens[1:]
	}
	if ttl == nil || len(tokens) < 2 || tokens[0].quoted || tokens[1].quoted {
		return errMalformed
	}
	kind := strings.ToUpper(tokens[0].text)
	for i := start; i <= stop; i += step {
		name, ok := substitute(owner, i)
		value, valid := substitute(tokens[1].text, i)
		if !ok || !valid {
			return errMalformed
		}
		parsed, err := readFileName(fileToken{text: name}, f.current)
		if err != nil {
			return err
		}
		f.owner, f.ownerKnown = parsed, true
		if !parsed.below(f.origin) {
			return nil
		}
		data := &fileData{tokens: []fileToken{{text: value}}, origin: f.current}
		text := data.record(kind)
		if data.failed || len(data.tokens) > 0 {
			return errMalformed
		}
		if err := f.add(kind, *ttl, text); err != nil {
			return err
		}
	}
	if rest := tokens[2:]; len(rest) > 0 {
		// The reader goes on in the same line, as if it began with a space.
		return f.readRecord(fileLine{indented: true, tokens: rest})
	}
	return nil
}

// readRange reads start-stop or start-stop/step.
func readRange(text string) (start, stop, step int64, ok bool) {
	first, rest, found := strings.Cut(text, "-")
	last, steps, stepped := strings.Cut(rest, "/")
	if !stepped {
		steps = "1"
	}
	if i := strings.LastIndex(steps, "/"); i >= 0 {
		// dnspython keeps only the last step.
		steps = steps[i+1:]
	}
	numbers := make([]int64, 3)
	for i, digits := range []string{first, last, steps} {
		number, err := strconv.ParseInt(digits, 10, 32)
		if err != nil || !isDigits(digits) {
			return 0, 0, 0, false
		}
		numbers[i] = number
	}
	start, stop, step = numbers[0], numbers[1], numbers[2]
	return start, stop, step, found && start <= stop && step > 0
}

// substitute puts the counter in place of every $ in a template. A modifier
// ${offset,width,base} may follow, $$ stands for a dollar sign, and an escape
// stays as it is.
func substitute(template string, counter int64) (string, bool) {
	var text strings.Builder
	for i := 0; i < len(template); {
		switch {
		case template[i] == '\\':
			end := min(i+2, len(template))
			text.WriteString(template[i:end])
			i = end
			continue
		case template[i] != '$':
			text.WriteByte(template[i])
			i++
			continue
		case strings.HasPrefix(template[i+1:], "$"):
			text.WriteByte('$')
			i += 2
			continue
		}
		i++
		var offset int64
		width, base := 0, "d"
		if strings.HasPrefix(template[i:], "{") {
			match := generateModifier.FindStringSubmatch(template[i:])
			if match == nil {
				return "", false
			}
			var err error
			if offset, err = strconv.ParseInt(match[1], 10, 32); err != nil {
				return "", false
			}
			if match[2] != "" {
				if width, err = strconv.Atoi(match[2]); err != nil || width > maxGenerateWidth {
					return "", false
				}
			}
			if match[3] != "" {
				base = match[3]
			}
			i += len(match[0])
		}
		number, ok := formatCounter(counter+offset, width, base)
		if !ok {
			return "", false
		}
		text.WriteString(number)
	}
	return text.String(), true
}

func formatCounter(value int64, width int, base string) (string, bool) {
	radix := map[string]int{"d": 10, "o": 8, "x": 16, "X": 16, "n": 16, "N": 16}[base]
	upper := base == "X" || base == "N"
	if base == "n" || base == "N" {
		if value < 0 {
			return "", false
		}
		return nibbles(value, width, upper), true
	}
	sign := ""
	if value < 0 {
		sign, value = "-", -value
	}
	digits := strconv.FormatInt(value, radix)
	if upper {
		digits = strings.ToUpper(digits)
	}
	return sign + strings.Repeat("0", max(0, width-len(sign)-len(digits))) + digits, true
}

// nibbles writes a number as dotted hexadecimal digits, the lowest first. The
// width counts the dots, so an even one ends with a dot.
func nibbles(value int64, width int, upper bool) string {
	digits := "0123456789abcdef"
	if upper {
		digits = "0123456789ABCDEF"
	}
	var text strings.Builder
	for {
		text.WriteByte(digits[value&0xf])
		value >>= 4
		width = max(0, width-1)
		if width > 0 || value != 0 {
			text.WriteByte('.')
			width = max(0, width-1)
		}
		if value == 0 && width == 0 {
			return text.String()
		}
	}
}
