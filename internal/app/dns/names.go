package dns

import "strings"

// maxNameLength is the limit of Designate's name expressions.
const maxNameLength = 254

// checkDomain accepts what Designate's DomainField does.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/fields.py
func checkDomain(name string) error {
	labels := strings.Split(name, ".")
	if err := checkLabelLengths(labels); err != nil {
		return err
	}
	if !strings.HasSuffix(name, ".") {
		return valueError("Domain %s does not end with a dot", name)
	}
	if length := len([]rune(name)); length > maxNameLength {
		return valueError("The total length of %d characters exceeds the maximum limit of 254 characters", length)
	}
	for _, label := range labels[:len(labels)-1] {
		switch {
		case label == "":
			return valueError("Domain %s contains an empty label", name)
		case strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-"):
			return valueError("Label %s cannot start or end with a hyphen", label)
		case !isLabelText(label):
			return valueError("Label %s contains characters that are not allowed", label)
		}
	}
	return nil
}

// checkHost accepts a domain whose first label may be a wildcard.
func checkHost(name string) error {
	if err := checkLabelLengths(strings.Split(name, ".")); err != nil {
		return err
	}
	if !strings.HasSuffix(name, ".") {
		return valueError("Host name %s does not end with a dot", name)
	}
	if !isDomain(name) && !isWildcard(name) {
		return valueError("Host name %s is invalid", name)
	}
	return nil
}

// checkServiceName accepts _service._protocol names for SRV record sets.
func checkServiceName(name string) error {
	labels := strings.Split(name, ".")
	if err := checkLabelLengths(labels); err != nil {
		return err
	}
	if !strings.HasSuffix(name, ".") {
		return valueError("Host name %s does not end with a dot", name)
	}
	valid := len(labels) > 3 && isDomain(strings.Join(labels[2:], "."))
	for _, label := range labels[:min(2, len(labels))] {
		valid = valid && len(label) > 1 && label[0] == '_' && isLabelText(label)
	}
	if !valid {
		return valueError("Host name %s is not a SRV record", name)
	}
	return nil
}

func checkEmail(email string) error {
	if strings.Count(email, "@") != 1 {
		return valueError("%s is not an email", email)
	}
	if !isDomain(strings.Replace(email, "@", ".", 1) + ".") {
		return valueError("Email %s is invalid", email)
	}
	return nil
}

func checkLabelLengths(labels []string) error {
	for _, label := range labels {
		if len([]rune(label)) > 63 {
			return valueError("Host %s is too long", label)
		}
	}
	return nil
}

// isDomain matches RE_ZONENAME.
func isDomain(name string) bool {
	labels := strings.Split(name, ".")
	if len(name) > maxNameLength || len(labels) < 2 || labels[len(labels)-1] != "" {
		return false
	}
	for _, label := range labels[:len(labels)-1] {
		if len(label) > 63 || !isLabelText(label) || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func isWildcard(name string) bool {
	rest, ok := strings.CutPrefix(name, "*.")
	return ok && len(name) <= maxNameLength && (rest == "" || isDomain(rest))
}

func isLabelText(label string) bool {
	return label != "" && strings.IndexFunc(label, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) < 0
}

// sameName compares names as Designate's database collation does.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }
