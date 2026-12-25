package baremetal

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// patchOperation is one operation of an RFC 6902 document.
type patchOperation struct {
	op, path string
	value    any
	hasValue bool
	raw      map[string]any
	// hidden says that the container of the path can hold secrets.
	hidden bool
}

type patchDocument []patchOperation

var (
	// The path pattern refuses "~", so an escaped key cannot reach a patch even
	// from microversion 1.98 on.
	patchPath     = regexp.MustCompile(`^(/[\p{L}\p{N}_-]+)+$`)
	invalidEscape = regexp.MustCompile(`~([^01]|$)`)
	patchSchema   = objectSchema{
		required: []string{"op", "path"},
		properties: map[string]property{
			"path":  {types: []string{"string"}, check: refusePatchPath},
			"op":    {types: []string{"string"}, enum: []string{"add", "replace", "remove"}},
			"value": {},
		},
	}
)

func refusePatchPath(value any) string {
	if path, _ := value.(string); !patchPath.MatchString(path) {
		return Repr(value) + ` does not match '^(/[\\w-]+)+$'`
	}
	return ""
}

// parsePatch validates the body of a PATCH request.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py
func parsePatch(body any) (patchDocument, error) {
	items, ok := body.([]any)
	if !ok {
		return nil, invalid("Schema error for patch: %s is not of type 'array'", Repr(body))
	}
	var patch patchDocument
	for _, item := range items {
		if err := patchSchema.check("patch", item); err != nil {
			return nil, err
		}
		patch = append(patch, readOperation(item))
	}
	return patch, nil
}

func freePatch(body any) patchDocument {
	items, _ := body.([]any)
	var patch patchDocument
	for _, item := range items {
		patch = append(patch, readOperation(item))
	}
	return patch
}

func readOperation(item any) patchOperation {
	raw := documentOf(item)
	operation := patchOperation{raw: raw}
	operation.op, _ = raw["op"].(string)
	operation.path, _ = raw["path"].(string)
	operation.value, operation.hasValue = raw["value"]
	return operation
}

func (p patchDocument) values(path string) []any {
	var values []any
	for _, operation := range p {
		if operation.path == path && operation.op != "remove" {
			values = append(values, operation.value)
		}
	}
	return values
}

func (p patchDocument) touches(path string) bool {
	return slices.ContainsFunc(p, func(operation patchOperation) bool { return operation.path == path })
}

// removes reports whether the patch removes the path or something below it.
func (p patchDocument) removes(path string) bool {
	return slices.ContainsFunc(p, func(operation patchOperation) bool {
		return operation.op == "remove" && strings.HasPrefix(operation.path+"/", path+"/")
	})
}

func (p patchDocument) checkFields(allowed []string) error {
	for _, operation := range p {
		parts := strings.Split(operation.path, "/")
		if len(parts) < 2 {
			return refuse(KindInternal, "list index out of range")
		}
		if !slices.Contains(allowed, parts[1]) {
			return invalid("Cannot patch %s. Only the following can be updated: %s",
				operation.path, strings.Join(allowed, ", "))
		}
	}
	return nil
}

// apply changes a copy of the attributes as jsonpatch does.
func (p patchDocument) apply(attributes map[string]any) (map[string]any, error) {
	patched := domain.CloneDocument(attributes)
	for _, operation := range p {
		if _, known := patched[strings.TrimLeft(operation.path, "/")]; !known &&
			operation.op == "add" && strings.Count(operation.path, "/") == 1 {
			return nil, invalid("Adding a new attribute (%s) to the root of the resource is not allowed",
				operation.path)
		}
	}
	for _, operation := range p {
		reason := ""
		if tokens, malformed := pointerTokens(operation.path); malformed != "" {
			reason = malformed
		} else {
			_, reason = applyAt(patched, tokens, operation)
		}
		if reason != "" {
			return nil, invalid("Couldn't apply patch '%s'. Reason: %s", Repr(operation.raw), reason)
		}
	}
	return patched, nil
}

func pointerTokens(path string) ([]string, string) {
	rest, rooted := strings.CutPrefix(path, "/")
	if !rooted {
		return nil, "Location must start with /"
	}
	if escape := invalidEscape.FindString(path); escape != "" {
		return nil, "Found invalid escape " + escape
	}
	tokens := strings.Split(rest, "/")
	for i, token := range tokens {
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
	}
	return tokens, ""
}

// shown is a container in an error message. Ironic quotes stored credentials
// there, which SandStack hides as it does in a node.
func (o patchOperation) shown(container map[string]any) string {
	field := strings.Split(o.path, "/")[1]
	if o.hidden || field == "driver_info" || field == "instance_info" {
		return maskedSecret
	}
	return Repr(container)
}

// hiding keeps the stored content of more fields out of error messages.
func (p patchDocument) hiding(fields ...string) patchDocument {
	marked := slices.Clone(p)
	for i, operation := range marked {
		marked[i].hidden = slices.Contains(fields, strings.Split(operation.path, "/")[1])
	}
	return marked
}

// applyAt changes a container and returns it, since an array may move.
func applyAt(container any, tokens []string, operation patchOperation) (any, string) {
	token, last := tokens[0], len(tokens) == 1
	if last && operation.op != "remove" && !operation.hasValue {
		return nil, "The operation does not contain a 'value' member"
	}
	switch container := container.(type) {
	case map[string]any:
		current, present := container[token]
		if !last {
			if !present {
				return nil, fmt.Sprintf("member '%s' not found in %s", token, operation.shown(container))
			}
			changed, reason := applyAt(current, tokens[1:], operation)
			if reason == "" {
				container[token] = changed
			}
			return container, reason
		}
		switch {
		case operation.op == "remove" && !present:
			return nil, fmt.Sprintf("can't remove a non-existent object %s", pythontext.Repr(token))
		case operation.op == "replace" && !present:
			return nil, fmt.Sprintf("can't replace a non-existent object %s", pythontext.Repr(token))
		case operation.op == "remove":
			delete(container, token)
		default:
			container[token] = domain.CloneValue(operation.value)
		}
		return container, ""
	case []any:
		return applyToArray(container, tokens, operation)
	default:
		return nil, fmt.Sprintf("Unable to fully resolve json pointer /%s", strings.Join(tokens, "/"))
	}
}

func applyToArray(array []any, tokens []string, operation patchOperation) (any, string) {
	token, last := tokens[0], len(tokens) == 1
	index, err := strconv.Atoi(token)
	switch {
	case token == "-" && last && operation.op == "add":
		index = len(array)
	case err != nil || index < 0:
		return nil, fmt.Sprintf("'%s' is not a valid sequence index", token)
	case last && operation.op == "add" && index > len(array):
		return nil, "can't insert outside of list"
	case last && operation.op == "add":
	case index >= len(array) && operation.op == "replace":
		return nil, "can't replace outside of list"
	case index >= len(array):
		return nil, "can't remove a non-existent object '" + token + "'"
	}
	if !last {
		changed, reason := applyAt(array[index], tokens[1:], operation)
		if reason == "" {
			array[index] = changed
		}
		return array, reason
	}
	switch operation.op {
	case "add":
		return slices.Insert(array, index, domain.CloneValue(operation.value)), ""
	case "replace":
		array[index] = domain.CloneValue(operation.value)
		return array, ""
	default:
		return slices.Delete(array, index, index+1), ""
	}
}
