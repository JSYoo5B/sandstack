package healthcheck

import (
	"encoding/json"
	"strconv"
	"strings"
)

func jsonBody(reasons []string) string {
	body, _ := json.MarshalIndent(struct {
		Detailed bool     `json:"detailed"`
		Reasons  []string `json:"reasons"`
	}{Reasons: append([]string{}, reasons...)}, "", "    ")
	return string(body)
}

// htmlBody keeps the blank lines oslo.middleware's template leaves behind.
func htmlBody(reasons []string) string {
	var body strings.Builder
	body.WriteString("<HTML>\n<HEAD><TITLE>Healthcheck Status</TITLE></HEAD>\n<BODY>\n\n")
	body.WriteString("<H2>Result of " + strconv.Itoa(len(reasons)) + " checks:</H2>\n")
	body.WriteString("<TABLE bgcolor=\"#ffffff\" border=\"1\">\n<TBODY>\n<TR>\n\n<TH>\nReason\n</TH>\n</TR>\n")
	for _, reason := range reasons {
		body.WriteString("<TR>\n\n    <TD>" + reason + "</TD>\n\n</TR>")
	}
	body.WriteString("\n</TBODY>\n</TABLE>\n<HR></HR>\n\n</BODY>\n</HTML>")
	return body.String()
}
