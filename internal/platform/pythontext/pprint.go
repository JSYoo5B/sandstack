package pythontext

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const width = 72

type Entry struct {
	Key   string
	Value any
}

type Dict []Entry

type Printer struct {
	Leaf func(any) string
}

func (printer Printer) Format(value any) string {
	var out strings.Builder
	printing{Printer: printer, out: &out}.format(value, 0, 0, 0)
	return out.String()
}

func (printer Printer) Repr(value any) string {
	switch typed := value.(type) {
	case Dict:
		members := make([]string, len(typed))
		for i, item := range typed {
			members[i] = printer.Leaf(item.Key) + ": " + printer.Repr(item.Value)
		}
		return "{" + strings.Join(members, ", ") + "}"
	case map[string]any:
		return printer.Repr(sortedDict(typed))
	case []any:
		items := make([]string, len(typed))
		for i, item := range typed {
			items[i] = printer.Repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return fmt.Sprint(typed)
	}
	return printer.Leaf(value)
}

func sortedDict(values map[string]any) Dict {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	dict := make(Dict, 0, len(keys))
	for _, key := range keys {
		dict = append(dict, Entry{Key: key, Value: values[key]})
	}
	return dict
}

type printing struct {
	Printer
	out *strings.Builder
}

func (p printing) format(value any, indent, allowance, level int) {
	rep := p.Repr(value)
	if utf8.RuneCountInString(rep) > width-indent-allowance {
		switch typed := value.(type) {
		case Dict:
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

func (p printing) dictItems(items Dict, indent, allowance, level int) {
	indent++
	for i, item := range items {
		last := i == len(items)-1
		key := p.Leaf(item.Key)
		p.out.WriteString(key + ": ")
		itemAllowance := 1
		if last {
			itemAllowance = allowance
		}
		p.format(item.Value, indent+utf8.RuneCountInString(key)+2, itemAllowance, level)
		if !last {
			p.out.WriteString(",\n" + strings.Repeat(" ", indent))
		}
	}
}

func (p printing) listItems(items []any, indent, allowance, level int) {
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

var chunkPattern = regexp.MustCompile(`\S*\s*`)

func (p printing) str(text string, indent, allowance, level int) {
	if text == "" {
		p.out.WriteString(p.Leaf(text))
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
	maxWidth := width - indent
	firstWidth := maxWidth
	var chunks []string
	var rep string
	for i, line := range lines {
		rep = p.Leaf(line)
		if i == len(lines)-1 {
			firstWidth -= allowance
		}
		if utf8.RuneCountInString(rep) <= firstWidth {
			chunks = append(chunks, rep)
			continue
		}
		parts := chunkPattern.FindAllString(line, -1)
		secondWidth := maxWidth
		current := ""
		for j, part := range parts {
			candidate := current + part
			if j == len(parts)-1 && i == len(lines)-1 {
				secondWidth -= allowance
			}
			if utf8.RuneCountInString(p.Leaf(candidate)) > secondWidth {
				if current != "" {
					chunks = append(chunks, p.Leaf(current))
				}
				current = part
			} else {
				current = candidate
			}
		}
		if current != "" {
			chunks = append(chunks, p.Leaf(current))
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
