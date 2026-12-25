package dns

import (
	"slices"
	"strings"
)

var (
	httpsParameters = []string{"alpn", "ipv4hint", "ipv6hint", "port", "ech", "no-default-alpn", "mandatory"}
	svcbParameters  = append(slices.Clone(httpsParameters), "dohpath")
	alpnProtocols   = []string{"h3", "h2", "h2c", "http/1.1", "http/1.0"}
)

func checkHTTPS(data string) error {
	_, err := parseServiceBinding(data, httpsParameters)
	return err
}

func checkSVCB(data string) error {
	_, err := parseServiceBinding(data, svcbParameters)
	return err
}

// checkDNSServer applies the rule for SVCB records of a _dns name: HTTP/2 and
// HTTP/3 need a dohpath.
func checkDNSServer(data string) error {
	parameters, err := parseServiceBinding(data, svcbParameters)
	if err != nil {
		return err
	}
	protocols, ok := parameters["alpn"]
	if !ok {
		return errRecordData
	}
	_, hasPath := parameters["dohpath"]
	for _, protocol := range strings.Split(protocols, ",") {
		if (protocol == "h2" || protocol == "h3") && !hasPath {
			return errRecordData
		}
	}
	return nil
}

func parseServiceBinding(data string, supported []string) (map[string]string, error) {
	fields := strings.Split(data, " ")
	if len(fields) < 2 || !isInteger(fields[0], 65535) || checkDomain(fields[1]) != nil {
		return nil, errRecordData
	}
	parameters := make(map[string]string)
	for _, field := range fields[2:] {
		name, value, ok := strings.Cut(field, "=")
		switch {
		case field == "no-default-alpn":
			parameters[field] = ""
		case !ok:
			return nil, errRecordData
		case !strings.Contains(value, "="):
			parameters[name] = value
		case strings.HasPrefix(name, "ech"):
			parameters[name] = joinPadding(value)
		}
	}
	for name, value := range parameters {
		if !slices.Contains(supported, name) || !isServiceParameter(name, value, parameters) {
			return nil, errRecordData
		}
	}
	return parameters, nil
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/rrdata_svcb.py
func joinPadding(value string) string {
	parts := strings.Split(value, "=")
	for at, part := range parts {
		if part == "" {
			parts[at] = "="
		}
	}
	return strings.Join(parts, "")
}

func isServiceParameter(name, value string, all map[string]string) bool {
	if name != "no-default-alpn" && name != "port" && len([]rune(name+"="+value)) > 255 {
		return false
	}
	each := func(valid func(string) bool) bool {
		return !slices.ContainsFunc(strings.Split(value, ","), func(item string) bool { return !valid(item) })
	}
	switch name {
	case "alpn":
		return each(func(item string) bool { return slices.Contains(alpnProtocols, item) })
	case "no-default-alpn":
		_, ok := all["alpn"]
		return ok
	case "ipv4hint":
		return each(func(item string) bool { return checkIPv4(item) == nil })
	case "ipv6hint":
		return each(func(item string) bool { return checkIPv6(item) == nil })
	case "port":
		return isNumeric(value) && len([]rune(name+"="+value)) <= 10
	case "ech":
		return !strings.Contains(value, `\`) && isBase64(value)
	case "mandatory":
		return len(strings.Split(value, ",")) <= len(all) &&
			each(func(item string) bool { _, ok := all[item]; return ok })
	default:
		return strings.HasPrefix(value, "/") && len([]rune(value)) >= 7 && strings.Contains(value, "{?dns}")
	}
}
