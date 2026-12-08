package identity

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const pformatWidth = 72

type pyItem struct {
	key   string
	value any
}

type pyDict []pyItem

func (d pyDict) get(key string) (any, bool) {
	for _, item := range d {
		if item.key == key {
			return item.value, true
		}
	}
	return nil, false
}

func legacyValidate(definition pyDict, instance any) error {
	for _, keyword := range definition {
		if message, failed := legacyKeyword(definition, keyword, instance); failed {
			return appidentity.ValidationError{Message: message + "\n\nFailed validating " + pythonRepr(keyword.key) +
				" in schema:\n    " + pformatIndented(definition) + "\n\nOn instance:\n    " + pformatIndented(instance)}
		}
	}
	return nil
}

func legacyKeyword(definition pyDict, keyword pyItem, instance any) (string, bool) {
	switch keyword.key {
	case "type":
		var kinds []string
		switch value := keyword.value.(type) {
		case string:
			kinds = []string{value}
		case []any:
			for _, kind := range value {
				kinds = append(kinds, kind.(string))
			}
		}
		for _, kind := range kinds {
			if legacyIsType(instance, kind) {
				return "", false
			}
		}
		quoted := make([]string, len(kinds))
		for i, kind := range kinds {
			quoted[i] = pythonRepr(kind)
		}
		return pyRepr(instance) + " is not of type " + strings.Join(quoted, ", "), true

	case "minLength", "maxLength", "pattern":
		text, ok := instance.(string)
		if !ok {
			return "", false
		}
		length := int64(utf8.RuneCountInString(text))
		switch keyword.key {
		case "minLength":
			if minimum := keyword.value.(int64); length < minimum {
				if minimum == 1 {
					return pythonRepr(text) + " should be non-empty", true
				}
				return pythonRepr(text) + " is too short", true
			}
		case "maxLength":
			if length > keyword.value.(int64) {
				return pythonRepr(text) + " is too long", true
			}
		case "pattern":
			if pattern := keyword.value.(string); !regexp.MustCompile(pattern).MatchString(text) {
				return pythonRepr(text) + " does not match " + pythonRepr(pattern), true
			}
		}
	case "maxItems":
		if items, ok := instance.([]any); ok && int64(len(items)) > keyword.value.(int64) {
			return pyRepr(items) + " is too long", true
		}
	case "uniqueItems":
		if items, ok := instance.([]any); ok && !uniqueStrings(items) {
			return pyRepr(items) + " has non-unique elements", true
		}
	}
	return "", false
}

func legacyIsType(instance any, kind string) bool {
	switch kind {
	case "null":
		return instance == nil
	case "string":
		_, ok := instance.(string)
		return ok
	case "array":
		_, ok := instance.([]any)
		return ok
	}
	return false
}

func uniqueStrings(items []any) bool {
	seen := map[any]bool{}
	for _, item := range items {
		if seen[item] {
			return false
		}
		seen[item] = true
	}
	return true
}

func pformatIndented(value any) string {
	return strings.ReplaceAll(pformat(value), "\n", "\n    ")
}

func pformat(value any) string {
	var builder strings.Builder
	printer := pyPrinter{out: &builder}
	printer.format(value, 0, 0, 0)
	return builder.String()
}

type pyPrinter struct {
	out *strings.Builder
}

func (p pyPrinter) format(value any, indent, allowance, level int) {
	rep := pyRepr(value)
	if utf8.RuneCountInString(rep) > pformatWidth-indent-allowance {
		switch typed := value.(type) {
		case pyDict:
			p.out.WriteString("{")
			if len(typed) > 0 {
				p.dictItems(typed, indent, allowance+1, level+1)
			}
			p.out.WriteString("}")
			return
		case map[string]any:
			p.format(sortedDict(typed), indent, allowance, level)
			return
		case []any:
			p.out.WriteString("[")
			p.listItems(typed, indent, allowance+1, level+1)
			p.out.WriteString("]")
			return
		case string:
			p.str(typed, indent, allowance, level+1)
			return
		}
	}
	p.out.WriteString(rep)
}

func (p pyPrinter) dictItems(items pyDict, indent, allowance, level int) {
	indent++
	for i, item := range items {
		last := i == len(items)-1
		key := pythonRepr(item.key)
		p.out.WriteString(key + ": ")
		itemAllowance := 1
		if last {
			itemAllowance = allowance
		}
		p.format(item.value, indent+utf8.RuneCountInString(key)+2, itemAllowance, level)
		if !last {
			p.out.WriteString(",\n" + strings.Repeat(" ", indent))
		}
	}
}

func (p pyPrinter) listItems(items []any, indent, allowance, level int) {
	indent++
	for i, item := range items {
		if i > 0 {
			p.out.WriteString(",\n" + strings.Repeat(" ", indent))
		}
		itemAllowance := 1
		if i == len(items)-1 {
			itemAllowance = allowance
		}
		p.format(item, indent, itemAllowance, level)
	}
}

var pyChunks = regexp.MustCompile(`\S*\s*`)

func (p pyPrinter) str(text string, indent, allowance, level int) {
	if text == "" {
		p.out.WriteString(pythonRepr(text))
		return
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if level == 1 {
		indent++
		allowance++
	}
	maxWidth := pformatWidth - indent
	firstWidth := maxWidth
	var chunks []string
	var rep string
	for i, line := range lines {
		rep = pythonRepr(line)
		if i == len(lines)-1 {
			firstWidth -= allowance
		}
		if utf8.RuneCountInString(rep) <= firstWidth {
			chunks = append(chunks, rep)
			continue
		}
		parts := pyChunks.FindAllString(line, -1)
		secondWidth := maxWidth
		current := ""
		for j, part := range parts {
			candidate := current + part
			if j == len(parts)-1 && i == len(lines)-1 {
				secondWidth -= allowance
			}
			if utf8.RuneCountInString(pythonRepr(candidate)) > secondWidth {
				if current != "" {
					chunks = append(chunks, pythonRepr(current))
				}
				current = part
			} else {
				current = candidate
			}
		}
		if current != "" {
			chunks = append(chunks, pythonRepr(current))
		}
	}
	if len(chunks) == 1 {
		p.out.WriteString(rep)
		return
	}
	if level == 1 {
		p.out.WriteString("(")
	}
	for i, chunk := range chunks {
		if i > 0 {
			p.out.WriteString("\n" + strings.Repeat(" ", indent))
		}
		p.out.WriteString(chunk)
	}
	if level == 1 {
		p.out.WriteString(")")
	}
}

func pyRepr(value any) string {
	switch typed := value.(type) {
	case pyDict:
		members := make([]string, len(typed))
		for i, item := range typed {
			members[i] = pythonRepr(item.key) + ": " + pyRepr(item.value)
		}
		return "{" + strings.Join(members, ", ") + "}"
	case map[string]any:
		return pyRepr(sortedDict(typed))
	case []any:
		items := make([]string, len(typed))
		for i, item := range typed {
			items[i] = pyRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return fmt.Sprint(typed)
	}
	return pythonRepr(value)
}

func sortedDict(values map[string]any) pyDict {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	dict := make(pyDict, 0, len(keys))
	for _, key := range keys {
		dict = append(dict, pyItem{key: key, value: values[key]})
	}
	return dict
}
