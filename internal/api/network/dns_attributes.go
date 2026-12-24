package network

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const (
	dnsNameField       = "dns_name"
	dnsDomainField     = "dns_domain"
	dnsAssignmentField = "dns_assignment"
	maxFQDNLength      = 255
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/constants.py#L390-L394
var (
	dnsLabelPattern = regexp.MustCompile(
		`^([a-z0-9-]{1,63}|<project_id>|<project_name>|<user_name>|<user_id>)\n?$`)
	numericLabelPattern = regexp.MustCompile(`^[0-9]+\n?$`)
)

// ML2 stores these only with its DNS extension drivers, which are not loaded by
// default, so the values are checked and then dropped.
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/dns.py#L68-L101
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/dns_domain_ports.py#L68-L78
var (
	networkDNSAttributeSpecs = []attributeSpec{
		{name: dnsDomainField, post: true, put: true, check: checkDNSDomain},
	}
	portDNSAttributeSpecs = []attributeSpec{
		{name: dnsNameField, post: true, put: true, check: checkPortDNSName},
		{name: dnsAssignmentField},
		{name: dnsDomainField, post: true, put: true, check: checkDNSDomain},
	}
	floatingIPDNSAttributeSpecs = []attributeSpec{
		{name: dnsNameField, post: true, check: checkFloatingIPDNSName},
		{name: dnsDomainField, post: true, check: checkDNSDomain},
	}
)

func checkPortDNSName(field string, value json.RawMessage) error {
	name, err := convertDNSText(value)
	if err != nil {
		return err
	}
	if reason := dnsFormatReason(name); reason != "" {
		return invalidAttribute(field, reason)
	}
	return nil
}

func checkFloatingIPDNSName(field string, value json.RawMessage) error {
	name, err := convertDNSText(value)
	if err != nil {
		return err
	}
	if strings.HasSuffix(name, ".") {
		return invalidAttribute(field, fmt.Sprintf("'%s' is a FQDN. It should be a relative domain name", name))
	}
	if reason := dnsFormatReason(name); reason != "" {
		return invalidAttribute(field, reason)
	}
	if length := utf8.RuneCountInString(name); length > maxFQDNLength-3 {
		return invalidAttribute(field, fmt.Sprintf("'%s' contains %d characters. Adding a domain name will cause it "+
			"to exceed the maximum length of a FQDN of '%d'", name, length, maxFQDNLength))
	}
	return nil
}

func checkDNSDomain(field string, value json.RawMessage) error {
	domain, err := convertDNSText(value)
	if err != nil {
		return err
	}
	if domain != "" && !strings.HasSuffix(domain, ".") {
		return invalidAttribute(field, fmt.Sprintf("'%s' is not a FQDN", domain))
	}
	if reason := dnsFormatReason(domain); reason != "" {
		return invalidAttribute(field, reason)
	}
	if length := utf8.RuneCountInString(domain); length > maxFQDNLength-2 {
		return invalidAttribute(field, fmt.Sprintf("'%s' contains %d characters. Adding a sub-domain will cause it "+
			"to exceed the maximum length of a FQDN of '%d'", domain, length, maxFQDNLength))
	}
	return nil
}

func convertDNSText(value json.RawMessage) (string, error) {
	var text string
	if !decodeCreateField(value, &text) {
		return "", invalidResourceInput("Input value %s must be string type", pythonText(value))
	}
	return pythontext.Lower(text), nil
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/dns.py#L23-L60
func dnsFormatReason(data string) string {
	if data == "" {
		return ""
	}
	reason := dnsLabelsReason(strings.TrimSuffix(data, "."))
	if reason == "" {
		return ""
	}
	return fmt.Sprintf("'%s' not a valid PQDN or FQDN. Reason: %s", data, reason)
}

func dnsLabelsReason(name string) string {
	if utf8.RuneCountInString(name) > maxFQDNLength {
		return fmt.Sprintf("'%s' exceeds the %d character FQDN limit", name, maxFQDNLength)
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		switch {
		case label == "":
			return "Encountered an empty component"
		case strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-"):
			return fmt.Sprintf("Name '%s' must not start or end with a hyphen", label)
		case !dnsLabelPattern.MatchString(label):
			return fmt.Sprintf("Name '%s' must be 1-63 characters long, each of which can only be "+
				"alphanumeric or a hyphen", label)
		}
	}
	if last := labels[len(labels)-1]; len(labels) > 1 && numericLabelPattern.MatchString(last) {
		return fmt.Sprintf("TLD '%s' must not be all numeric", last)
	}
	return ""
}
