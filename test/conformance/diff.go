package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type Kind string

const (
	KindMissingExchange Kind = "missing-exchange"
	KindExtraExchange   Kind = "extra-exchange"
	KindStatus          Kind = "status"
	KindHeader          Kind = "header"
	KindMissingField    Kind = "missing-field"
	KindExtraField      Kind = "extra-field"
	KindType            Kind = "type"
	KindValue           Kind = "value"
	KindMessage         Kind = "message"
)

type Difference struct {
	Exchange  string `json:"exchange"`
	Subject   int    `json:"subject_sequence,omitempty"`
	Reference int    `json:"reference_sequence,omitempty"`
	Field     string `json:"field,omitempty"`
	Kind      Kind   `json:"kind"`
	Got       string `json:"subject,omitempty"`
	Want      string `json:"reference,omitempty"`
	Allowed   string `json:"allowed,omitempty"`
}

func Compare(subject, reference Transcript) []Difference {
	var differences []Difference
	for _, pair := range align(subject.Exchanges, reference.Exchanges) {
		switch {
		case pair.subject == nil:
			differences = append(differences, Difference{
				Exchange:  pair.reference.Key(),
				Reference: pair.reference.Sequence,
				Kind:      KindMissingExchange,
			})
		case pair.reference == nil:
			differences = append(differences, Difference{
				Exchange: pair.subject.Key(),
				Subject:  pair.subject.Sequence,
				Kind:     KindExtraExchange,
			})
		default:
			differences = append(differences, compareExchange(*pair.subject, *pair.reference)...)
		}
	}
	return differences
}

type exchangePair struct {
	subject   *Exchange
	reference *Exchange
}

func align(subject, reference []Exchange) []exchangePair {
	lengths := make([][]int, len(subject)+1)
	for i := range lengths {
		lengths[i] = make([]int, len(reference)+1)
	}
	for i := len(subject) - 1; i >= 0; i-- {
		for j := len(reference) - 1; j >= 0; j-- {
			if subject[i].Key() == reference[j].Key() {
				lengths[i][j] = lengths[i+1][j+1] + 1
			} else {
				lengths[i][j] = max(lengths[i+1][j], lengths[i][j+1])
			}
		}
	}

	var pairs []exchangePair
	i, j := 0, 0
	for i < len(subject) && j < len(reference) {
		switch {
		case subject[i].Key() == reference[j].Key():
			pairs = append(pairs, exchangePair{subject: &subject[i], reference: &reference[j]})
			i++
			j++
		case lengths[i+1][j] >= lengths[i][j+1]:
			pairs = append(pairs, exchangePair{subject: &subject[i]})
			i++
		default:
			pairs = append(pairs, exchangePair{reference: &reference[j]})
			j++
		}
	}
	for ; i < len(subject); i++ {
		pairs = append(pairs, exchangePair{subject: &subject[i]})
	}
	for ; j < len(reference); j++ {
		pairs = append(pairs, exchangePair{reference: &reference[j]})
	}
	return pairs
}

func compareExchange(subject, reference Exchange) []Difference {
	base := Difference{
		Exchange:  subject.Key(),
		Subject:   subject.Sequence,
		Reference: reference.Sequence,
	}
	var differences []Difference
	add := func(field string, kind Kind, got, want string) {
		difference := base
		difference.Field = field
		difference.Kind = kind
		difference.Got = got
		difference.Want = want
		differences = append(differences, difference)
	}

	if subject.Status != reference.Status {
		add("status", KindStatus, fmt.Sprint(subject.Status), fmt.Sprint(reference.Status))
	}
	compareHeaders("request.header", subject.RequestHeaders, reference.RequestHeaders, add)
	compareValues("request.body", subject.RequestBody, reference.RequestBody, add)
	compareHeaders("response.header", subject.ResponseHeaders, reference.ResponseHeaders, add)
	compareValues("response.body", subject.ResponseBody, reference.ResponseBody, add)
	return differences
}

func compareHeaders(prefix string, subject, reference map[string]string, add func(string, Kind, string, string)) {
	names := map[string]bool{}
	for name := range subject {
		names[name] = true
	}
	for name := range reference {
		names[name] = true
	}
	for _, name := range sortedKeys(names) {
		got, inSubject := subject[name]
		want, inReference := reference[name]
		switch {
		case !inSubject:
			add(prefix+"."+name, KindHeader, "<absent>", want)
		case !inReference:
			add(prefix+"."+name, KindHeader, got, "<absent>")
		case got != want:
			add(prefix+"."+name, KindHeader, got, want)
		}
	}
}

func compareValues(field string, subject, reference any, add func(string, Kind, string, string)) {
	subjectType, referenceType := typeName(subject), typeName(reference)
	if subjectType != referenceType {
		add(field, KindType, subjectType+" "+render(subject), referenceType+" "+render(reference))
		return
	}

	switch typed := subject.(type) {
	case map[string]any:
		other := reference.(map[string]any)
		keys := map[string]bool{}
		for key := range typed {
			keys[key] = true
		}
		for key := range other {
			keys[key] = true
		}
		for _, key := range sortedKeys(keys) {
			got, inSubject := typed[key]
			want, inReference := other[key]
			child := field + "." + key
			switch {
			case !inSubject:
				add(child, KindMissingField, "", render(want))
			case !inReference:
				add(child, KindExtraField, render(got), "")
			default:
				compareValues(child, got, want, add)
			}
		}
	case []any:
		other := reference.([]any)
		if key := identityField(field, typed, other); key != "" {
			compareKeyed(field, key, typed, other, add)
			return
		}
		for index := 0; index < max(len(typed), len(other)); index++ {
			child := fmt.Sprintf("%s[%d]", field, index)
			switch {
			case index >= len(typed):
				add(child, KindMissingField, "", render(other[index]))
			case index >= len(other):
				add(child, KindExtraField, render(typed[index]), "")
			default:
				compareValues(child, typed[index], other[index], add)
			}
		}
	default:
		if render(subject) != render(reference) {
			kind := KindValue
			if isMessageField(field) {
				kind = KindMessage
			}
			add(field, kind, render(subject), render(reference))
		}
	}
}

func identityField(path string, subject, reference []any) string {
	if len(subject) == 0 || len(reference) == 0 {
		return ""
	}
	candidates := []string{"type", "rel"}
	if unorderedKeys[path[strings.LastIndex(path, ".")+1:]] {
		candidates = append(candidates, "name")
	}
	for _, field := range candidates {
		if uniqueStrings(subject, field) && uniqueStrings(reference, field) {
			return field
		}
	}
	return ""
}

func uniqueStrings(elements []any, field string) bool {
	seen := map[string]bool{}
	for _, element := range elements {
		object, ok := element.(map[string]any)
		if !ok {
			return false
		}
		value, ok := object[field].(string)
		if !ok || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func compareKeyed(field, key string, subject, reference []any, add func(string, Kind, string, string)) {
	index := func(elements []any) (map[string]any, []string) {
		byKey := map[string]any{}
		var order []string
		for _, element := range elements {
			value := element.(map[string]any)[key].(string)
			byKey[value] = element
			order = append(order, value)
		}
		return byKey, order
	}
	subjectByKey, subjectOrder := index(subject)
	referenceByKey, referenceOrder := index(reference)

	for _, value := range subjectOrder {
		child := fmt.Sprintf("%s[%s=%s]", field, key, value)
		want, ok := referenceByKey[value]
		if !ok {
			add(child, KindExtraField, render(subjectByKey[value]), "")
			continue
		}
		compareValues(child, subjectByKey[value], want, add)
	}
	for _, value := range referenceOrder {
		if _, ok := subjectByKey[value]; !ok {
			add(fmt.Sprintf("%s[%s=%s]", field, key, value), KindMissingField, "", render(referenceByKey[value]))
		}
	}
}

func isMessageField(field string) bool {
	last := field[strings.LastIndex(field, ".")+1:]
	return last == "message" || last == "faultstring" || last == "detail"
}

func typeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number, float64, int:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func render(value any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprint(value)
	}
	encoded := bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
	const limit = 200
	if len(encoded) > limit {
		return string(encoded[:limit]) + "..."
	}
	return string(encoded)
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
