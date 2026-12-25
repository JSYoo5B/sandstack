package baremetal

import (
	"fmt"
	"math/big"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

var (
	stepInterfaces = []string{"vendor", "power", "management", "firmware", "deploy", "bios", "raid"}
	stepName       = &jsonRule{types: []string{"string"}, minLength: 1}
	stepOrder      = anySchemaOf(
		&jsonRule{types: []string{"integer"}, minimum: new(big.Float)},
		&jsonRule{types: []string{"string"}, minLength: 1, pattern: digits},
	)
	cleanStepSchema   = cleaningStep(stepInterfaces)
	serviceStepSchema = cleaningStep(append(slices.Clone(stepInterfaces), "network"))
	deployStepSchema  = &jsonRule{
		types: []string{"object"}, required: []string{"interface", "step", "args", "priority"}, closed: true,
		members: map[string]*jsonRule{
			"interface": {types: []string{"string"}, enum: stepInterfaces}, "step": stepName,
			"args": {types: []string{"object"}}, "priority": stepOrder,
		},
	}
	// The conductor runs these itself and drops them from the validated list.
	reservedSteps = []string{"power_on", "power_off", "reboot", "hold", "wait"}
	// cleanStepArguments are the clean steps of the enabled interfaces, with
	// the argument that each requires.
	//
	// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/drivers/modules/fake.py
	cleanStepArguments = map[string]string{
		"bios.apply_configuration": "List of BIOS settings, each item needs to contain a dictionary with " +
			"name/value pairs",
		"bios.factory_reset":       "",
		"bios.cache_bios_settings": "",
		"firmware.update": "List of Firmware components, each item needs to contain a dictionary with " +
			"name/value pairs",
	}
)

func cleaningStep(interfaces []string) *jsonRule {
	return &jsonRule{
		types: []string{"object"}, required: []string{"interface", "step"}, closed: true,
		members: map[string]*jsonRule{
			"interface": {enum: interfaces}, "step": stepName,
			"args": {types: []string{"object"}}, "order": stepOrder,
			"execute_on_child_nodes":     {types: []string{"boolean"}},
			"limit_child_node_execution": {types: []string{"array"}},
		},
	}
}

// checkSteps validates requested steps. Ironic adds the schema and the
// instance to the message, which SandStack leaves out.
func (s *Service) checkSteps(caller Caller, kind string, steps []any, schema *jsonRule) ([]map[string]any, error) {
	if message := listOf(schema).message(steps); message != "" {
		return nil, invalid("Invalid %s_steps: %s", kind, message)
	}
	documents := make([]map[string]any, 0, len(steps))
	for _, step := range steps {
		documents = append(documents, domain.CloneDocument(documentOf(step)))
	}
	for _, step := range documents {
		children, limited := step["limit_child_node_execution"].([]any)
		if step["execute_on_child_nodes"] != true || !limited {
			continue
		}
		for _, child := range children {
			ident, _ := child.(string)
			if !uuids.IsLike(ident) {
				return nil, invalid("Invalid entry detected for execute_on_child_node parameter in step %s.",
					pythonString(step["step"]))
			}
			if _, err := s.visibleNode(caller, ident, "node:set_provision_state"); err != nil {
				return nil, err
			}
		}
	}
	return documents, nil
}

func stepID(step map[string]any) string {
	return pythonString(step["interface"]) + "." + pythonString(step["step"])
}

// supportedSteps drops what the driver does not run itself and reports the
// first problems of the rest.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/steps.py
func supportedSteps(kind string, operation domain.Operation) ([]map[string]any, string) {
	var supported []map[string]any
	var problems []string
	for _, step := range operation.Steps {
		name, _ := step["step"].(string)
		if step["execute_on_child_nodes"] == true || slices.Contains(reservedSteps, name) {
			continue
		}
		required, known := cleanStepArguments[stepID(step)]
		if !known || kind != "clean" {
			problems = append(problems, fmt.Sprintf("node does not support this %s step: %s",
				kind, Repr(maskDocument(step))))
			continue
		}
		problems = append(problems, stepArgumentProblems(kind, step, required)...)
		if operation.DisableRamdisk {
			problems = append(problems, fmt.Sprintf("%s step %s requires booting a ramdisk", kind, stepID(step)))
		}
		step["abortable"], step["priority"] = false, 0
		supported = append(supported, step)
	}
	return supported, strings.Join(problems, "; ")
}

func stepArgumentProblems(kind string, step map[string]any, required string) []string {
	var problems, unexpected []string
	args := documentOf(step["args"])
	for name := range args {
		if name != "settings" || required == "" {
			unexpected = append(unexpected, name)
		}
	}
	if len(unexpected) > 0 {
		slices.Sort(unexpected)
		problems = append(problems, fmt.Sprintf("%s step %s has these unexpected arguments: %s",
			kind, stepID(step), strings.Join(unexpected, ", ")))
	}
	if _, given := args["settings"]; required != "" && !given {
		problems = append(problems, fmt.Sprintf("%s step %s is missing these required arguments: settings (%s)",
			kind, stepID(step), required))
	}
	return problems
}

// checkDeploySteps applies the check that runs before a deployment starts,
// which skips steps that the driver does not know.
func checkDeploySteps(node *domain.Node, steps []map[string]any) (disabled bool, err error) {
	for _, step := range steps {
		if stepID(step) != "deploy.deploy" {
			continue
		}
		priority, _ := parseInteger(step["priority"])
		if priority != nil && priority.Sign() == 0 {
			disabled = true
			continue
		}
		return false, invalid(`Failed to validate deploy or power info for node %s: Validation of deploy steps from `+
			`"deploy steps" argument failed.deploy step deploy on interface deploy is a core step and cannot be `+
			`overridden by user steps. It may be disabled by setting the priority to 0`, node.UUID)
	}
	return disabled, nil
}
