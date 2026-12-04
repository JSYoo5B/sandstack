package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

type AllowEntry struct {
	Scenario string `json:"scenario"`
	Exchange string `json:"exchange"`
	Field    string `json:"field"`
	Kind     Kind   `json:"kind,omitempty"`
	Reason   string `json:"reason"`
}

type AllowList []AllowEntry

func LoadAllowList(path string) (AllowList, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseAllowList(data)
}

func ParseAllowList(data []byte) (AllowList, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var entries AllowList
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("decode allow-list: %w", err)
	}
	for index, entry := range entries {
		if strings.TrimSpace(entry.Reason) == "" {
			return nil, fmt.Errorf("allow-list entry %d has no reason", index)
		}
		if entry.Scenario == "" || entry.Exchange == "" {
			return nil, errors.New("allow-list entries need a scenario and an exchange pattern")
		}
	}
	return entries, nil
}

func (l AllowList) Apply(scenario string, differences []Difference) []Difference {
	applied := make([]Difference, len(differences))
	for index, difference := range differences {
		applied[index] = difference
		for _, entry := range l {
			if entry.matches(scenario, difference) {
				applied[index].Allowed = entry.Reason
				break
			}
		}
	}
	return applied
}

func (e AllowEntry) matches(scenario string, difference Difference) bool {
	field := e.Field
	if field == "" {
		field = "*"
	}
	return glob(e.Scenario, scenario) &&
		glob(e.Exchange, difference.Exchange) &&
		glob(field, difference.Field) &&
		(e.Kind == "" || e.Kind == difference.Kind)
}

func glob(pattern, value string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == value
	}
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	for _, part := range parts[1 : len(parts)-1] {
		index := strings.Index(value, part)
		if index < 0 {
			return false
		}
		value = value[index+len(part):]
	}
	return strings.HasSuffix(value, parts[len(parts)-1])
}

func Unallowed(differences []Difference) []Difference {
	var unallowed []Difference
	for _, difference := range differences {
		if difference.Allowed == "" {
			unallowed = append(unallowed, difference)
		}
	}
	return unallowed
}

func Report(scenario, subject, reference string, differences []Difference) string {
	var report strings.Builder
	fmt.Fprintf(&report, "scenario: %s\nsubject: %s\nreference: %s\n", scenario, subject, reference)
	fmt.Fprintf(&report, "differences: %d (%d allowed)\n", len(differences), len(differences)-len(Unallowed(differences)))

	current := ""
	for _, difference := range differences {
		heading := fmt.Sprintf("%s (subject #%s, reference #%s)",
			difference.Exchange, sequence(difference.Subject), sequence(difference.Reference))
		if heading != current {
			fmt.Fprintf(&report, "\n%s\n", heading)
			current = heading
		}
		switch difference.Kind {
		case KindMissingExchange:
			report.WriteString("  missing-exchange: only the reference sent this request\n")
		case KindExtraExchange:
			report.WriteString("  extra-exchange: only the subject sent this request\n")
		case KindMissingField:
			fmt.Fprintf(&report, "  %s [%s]: reference %s\n", difference.Field, difference.Kind, difference.Want)
		case KindExtraField:
			fmt.Fprintf(&report, "  %s [%s]: subject %s\n", difference.Field, difference.Kind, difference.Got)
		default:
			fmt.Fprintf(&report, "  %s [%s]: subject %s, reference %s\n",
				difference.Field, difference.Kind, difference.Got, difference.Want)
		}
		if difference.Allowed != "" {
			fmt.Fprintf(&report, "    allowed: %s\n", difference.Allowed)
		}
	}
	return report.String()
}

func sequence(value int) string {
	if value == 0 {
		return "-"
	}
	return fmt.Sprint(value)
}
