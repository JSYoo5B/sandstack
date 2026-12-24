package dns

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

var (
	errUnknownOrigin = errors.New("the zone file does not begin with $ORIGIN")
	errMalformed     = errors.New("the zone file is malformed")
	errMissingSOA    = errors.New("the zone file has no SOA record for its origin")
	errOtherSOA      = errors.New("add() has non-origin SOA")
)

// fileName is a domain name as its escaped labels, without the root label.
type fileName []string

func (n fileName) String() string { return strings.Join(n, ".") + "." }

func (n fileName) below(origin fileName) bool {
	return len(n) >= len(origin) && slices.EqualFunc(n[len(n)-len(origin):], origin, strings.EqualFold)
}

// fileToken is a word or a quoted string with its escapes still in place.
type fileToken struct {
	text   string
	quoted bool
	// joined tokens follow the previous one without a space.
	joined bool
}

// fileLine is one entry of a zone file. Parentheses join several lines.
type fileLine struct {
	// indented entries reuse the previous owner name.
	indented bool
	tokens   []fileToken
}

// zoneFile is the state of dnspython's zone file reader. Designate reads an
// import with it.
//
// https://github.com/rthalley/dnspython/blob/v2.9.2/dns/zonefile.py
type zoneFile struct {
	text   string
	origin fileName
	// current is the latest $ORIGIN, which relative names belong to.
	current     fileName
	originKnown bool
	owner       fileName
	ownerKnown  bool

	// lastTTL is the latest TTL an entry stated, and defaultTTL the one of
	// $TTL or of the SOA record.
	lastTTL        *int64
	defaultTTL     *int64
	defaultFromSOA bool

	// generated counts the steps of the $GENERATE directives.
	generated int64

	entries []*fileEntry
	soa     *fileSOA
}

// fileEntry is one record set of the file.
type fileEntry struct {
	name fileName
	kind string
	ttl  int64
	data []string
}

type fileSOA struct {
	email                          string
	serial, refresh, retry, expire int64
	minimum                        int64
}

// readZoneFile turns a zone file into a zone and its record sets. The SOA
// record becomes the zone, and the name servers of the origin give way to
// the pool's.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/dnsutils.py#L254-L312
func readZoneFile(text string) (*domain.Zone, []*domain.RecordSet, error) {
	file := &zoneFile{text: text}
	for {
		line, more, err := file.next()
		if err != nil {
			return nil, nil, err
		}
		if err := file.read(line); err != nil {
			return nil, nil, err
		}
		if !more {
			break
		}
	}
	atOrigin := func(entry *fileEntry) bool {
		return len(entry.name) == len(file.origin) && entry.name.below(file.origin)
	}
	at := slices.IndexFunc(file.entries, func(entry *fileEntry) bool { return entry.kind == "SOA" && atOrigin(entry) })
	if at < 0 {
		return nil, nil, errMissingSOA
	}
	soa := file.soa
	zone := &domain.Zone{
		Name: file.origin.String(), Email: soa.email, Type: domain.ZonePrimary, TTL: file.entries[at].ttl,
		Serial: soa.serial, Retry: soa.retry, Expire: soa.expire,
	}
	var sets []*domain.RecordSet
	for _, entry := range file.entries {
		if entry.kind == "SOA" || entry.kind == "NS" && atOrigin(entry) {
			continue
		}
		set := &domain.RecordSet{Name: entry.name.String(), Type: entry.kind}
		if entry.ttl != 0 {
			set.TTL = &entry.ttl
		}
		for _, data := range entry.data {
			set.Records = append(set.Records, domain.Record{Data: data})
		}
		sets = append(sets, set)
	}
	return zone, sets, nil
}

// next reads one entry. It reports false with the last one. A carriage
// return ends a line as well, alone or before a newline.
func (f *zoneFile) next() (fileLine, bool, error) {
	var line fileLine
	depth, end := 0, -1
	for i := 0; i < len(f.text); {
		switch c := f.text[i]; c {
		case ' ', '\t':
			line.indented = line.indented || i == 0
			i++
		case '\r', '\n':
			i++
			if c == '\r' && i < len(f.text) && f.text[i] == '\n' {
				i++
			}
			if depth == 0 {
				f.text = f.text[i:]
				return line, true, nil
			}
		case ';':
			length := strings.IndexAny(f.text[i:], "\r\n")
			if length < 0 {
				length = len(f.text) - i
			}
			i += length
		case '(':
			depth++
			i++
		case ')':
			if depth--; depth < 0 {
				return line, false, errMalformed
			}
			i++
		default:
			quoted, joined := c == '"', i == end
			if quoted {
				i++
			}
			length := wordLength(f.text[i:], quoted)
			if length < 0 {
				return line, false, errMalformed
			}
			line.tokens = append(line.tokens, fileToken{text: f.text[i : i+length], quoted: quoted, joined: joined})
			i += length
			if quoted {
				i++
			}
			end = i
		}
	}
	f.text = ""
	if depth > 0 {
		return line, false, errMalformed
	}
	return line, false, nil
}

// wordLength finds the end of a word or of a quoted string. It is negative
// for a string or an escape without an end.
func wordLength(text string, quoted bool) int {
	delimiters := " \t\r\n;()\""
	if quoted {
		delimiters = `"`
	}
	for i := 0; i < len(text); i++ {
		switch {
		case strings.IndexByte(delimiters, text[i]) >= 0:
			return i
		case quoted && text[i] == '\n':
			return -1
		case text[i] == '\\':
			if i++; i == len(text) || !quoted && (text[i] == '\n' || text[i] == '\r') {
				return -1
			}
		}
	}
	if quoted {
		return -1
	}
	return len(text)
}

func (f *zoneFile) read(line fileLine) error {
	if len(line.tokens) == 0 {
		return nil
	}
	if first := line.tokens[0]; !line.indented && !first.quoted && strings.HasPrefix(first.text, "$") {
		return f.readDirective(strings.ToUpper(first.text), line.tokens[1:])
	}
	return f.readRecord(line)
}

func (f *zoneFile) readDirective(name string, arguments []fileToken) error {
	if name == "$GENERATE" {
		return f.generate(arguments)
	}
	if len(arguments) == 0 || arguments[0].quoted {
		return errMalformed
	}
	if name == "$ORIGIN" && !f.originKnown {
		// The name fails before the rest of the line is read.
		if _, err := readFileName(arguments[0], nil); err != nil {
			return err
		}
		if !isAbsolute(arguments[0].text) {
			return errUnknownOrigin
		}
	}
	if len(arguments) != 1 {
		return errMalformed
	}
	switch name {
	case "$TTL":
		ttl, ok := readFileTTL(arguments[0].text)
		if !ok {
			return errMalformed
		}
		f.defaultTTL, f.defaultFromSOA = &ttl, false
		return nil
	case "$ORIGIN":
		origin, err := readFileName(arguments[0], f.current)
		if err != nil {
			return err
		}
		if !f.originKnown {
			f.origin, f.originKnown = origin, true
		}
		f.current = origin
		return nil
	default:
		// $INCLUDE is off in Designate. $UNICODE is not read.
		return errMalformed
	}
}

func (f *zoneFile) readRecord(line fileLine) error {
	if !f.originKnown {
		return errUnknownOrigin
	}
	tokens := line.tokens
	if !line.indented {
		owner, err := readFileName(tokens[0], f.current)
		if err != nil {
			return err
		}
		f.owner, f.ownerKnown = owner, true
		tokens = tokens[1:]
	}
	if !f.ownerKnown {
		return errMalformed
	}
	if !f.owner.below(f.origin) {
		return nil
	}

	var ttl *int64
	takeTTL := func() {
		if ttl != nil || len(tokens) == 0 || tokens[0].quoted {
			return
		}
		if stated, ok := readFileTTL(tokens[0].text); ok {
			ttl, f.lastTTL = &stated, &stated
			tokens = tokens[1:]
		}
	}
	takeTTL()
	if len(tokens) > 0 && !tokens[0].quoted && strings.EqualFold(tokens[0].text, "IN") {
		tokens = tokens[1:]
	}
	takeTTL()
	if len(tokens) == 0 || tokens[0].quoted {
		return errMalformed
	}
	if ttl == nil {
		ttl = f.implicitTTL()
	}

	kind := strings.ToUpper(tokens[0].text)
	data := &fileData{tokens: tokens[1:], origin: f.current}
	var text string
	if kind == "SOA" {
		soa := data.soa()
		if data.failed || len(data.tokens) > 0 {
			return errMalformed
		}
		if f.owner.below(f.origin) && len(f.owner) == len(f.origin) {
			f.soa = &soa
		}
		if f.defaultTTL == nil {
			f.defaultTTL, f.defaultFromSOA = &soa.minimum, true
			if ttl == nil {
				ttl = f.implicitTTL()
			}
		}
	} else {
		text = data.record(kind)
		if data.failed || len(data.tokens) > 0 {
			return errMalformed
		}
	}
	if ttl == nil {
		return errMalformed
	}
	if kind == "SOA" && len(f.owner) != len(f.origin) {
		return errOtherSOA
	}
	return f.add(kind, *ttl, text)
}

// implicitTTL is the TTL of an entry that states none. One an earlier entry
// stated goes ahead of the SOA record's.
func (f *zoneFile) implicitTTL() *int64 {
	if f.lastTTL != nil && (f.defaultTTL == nil || f.defaultFromSOA) {
		return f.lastTTL
	}
	return f.defaultTTL
}

// add keeps the lowest TTL of a record set, and the last record of a type
// that can only have one.
func (f *zoneFile) add(kind string, ttl int64, data string) error {
	var set *fileEntry
	// The first spelling of a name counts.
	name := f.owner
	for _, entry := range f.entries {
		if len(entry.name) != len(f.owner) || !entry.name.below(f.owner) {
			continue
		}
		name = entry.name
		if entry.kind == kind {
			set = entry
			continue
		}
		if kind == "CNAME" {
			return errors.New("CNAME rdataset is not compatible with a regular data node")
		}
		if entry.kind == "CNAME" {
			return errors.New("rdataset type is not compatible with a CNAME node")
		}
	}
	if set == nil {
		set = &fileEntry{name: name, kind: kind, ttl: ttl}
		f.entries = append(f.entries, set)
	}
	set.ttl = min(set.ttl, ttl)
	switch {
	case kind == "SOA" || kind == "CNAME":
		set.data = []string{data}
	case !slices.Contains(set.data, data):
		set.data = append(set.data, data)
	}
	return nil
}

// readFileTTL reads seconds or BIND's units, such as 1h30m.
func readFileTTL(text string) (int64, bool) {
	if text == "" {
		return 0, false
	}
	units := map[byte]int64{'w': 604800, 'd': 86400, 'h': 3600, 'm': 60, 's': 1}
	var total, current int64
	pending := false
	for i := range len(text) {
		c := text[i]
		if c >= '0' && c <= '9' {
			current, pending = current*10+int64(c-'0'), true
			if current > 1<<32 {
				return 0, false
			}
			continue
		}
		unit, ok := units[c|0x20]
		if !ok || !pending {
			return 0, false
		}
		total, current, pending = total+current*unit, 0, false
	}
	if isDigits(text) {
		total = current
	} else if pending {
		return 0, false
	}
	return total, total < 1<<32
}

func isAbsolute(name string) bool {
	trimmed, ok := strings.CutSuffix(name, ".")
	return ok && (len(trimmed)-len(strings.TrimRight(trimmed, `\`)))%2 == 0
}

// readFileName completes a relative name with the origin. Names outside
// ASCII would need IDNA and are refused.
func readFileName(token fileToken, origin fileName) (fileName, error) {
	switch {
	case token.quoted || token.text == "":
		return nil, errMalformed
	case token.text == "@":
		return origin, nil
	case token.text == ".":
		return fileName{}, nil
	}
	text := token.text
	absolute := isAbsolute(text)
	if absolute {
		text = text[:len(text)-1]
	}
	var name fileName
	length := 1
	for _, label := range splitLabels(text) {
		raw, ok := unescape(label)
		if !ok || len(raw) == 0 || len(raw) > 63 {
			return nil, errMalformed
		}
		length += len(raw) + 1
		name = append(name, escape(raw, `"().;\@$`, ' '+1))
	}
	if !absolute {
		name = append(name, origin...)
		for _, label := range origin {
			length += len(label) + 1
		}
	}
	if length > 255 {
		return nil, errMalformed
	}
	return name, nil
}

func splitLabels(text string) []string {
	var labels []string
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '.':
			labels = append(labels, text[start:i])
			start = i + 1
		}
	}
	return append(labels, text[start:])
}

// unescape resolves \c and \ddd.
func unescape(text string) ([]byte, bool) {
	raw := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			raw = append(raw, text[i])
			continue
		}
		i++
		if i == len(text) {
			return nil, false
		}
		if text[i] < '0' || text[i] > '9' {
			raw = append(raw, text[i])
			continue
		}
		if i+3 > len(text) || !isDigits(text[i:i+3]) {
			return nil, false
		}
		code, _ := strconv.Atoi(text[i : i+3])
		if code > 255 {
			return nil, false
		}
		raw = append(raw, byte(code))
		i += 2
	}
	return raw, true
}

// escape writes bytes as dnspython prints them.
func escape(raw []byte, special string, lowest byte) string {
	var text strings.Builder
	for _, c := range raw {
		switch {
		case strings.IndexByte(special, c) >= 0:
			text.WriteByte('\\')
			text.WriteByte(c)
		case c < lowest || c > '~':
			fmt.Fprintf(&text, `\%03d`, c)
		default:
			text.WriteByte(c)
		}
	}
	return text.String()
}

// fileData takes the fields of one record. Any field that does not fit its
// type fails the whole record.
type fileData struct {
	tokens []fileToken
	origin fileName
	failed bool
}

// record reads the data of a type and prints it as dnspython does. The types
// left out make the zone file malformed.
func (d *fileData) record(kind string) string {
	switch kind {
	case "A", "AAAA":
		address, ok := readAddress(d.word(), kind == "A")
		d.require(ok)
		return addressText(address)
	case "CNAME", "NS", "PTR":
		return d.name()
	case "MX":
		return d.fields(d.integer(16), d.name())
	case "SRV":
		return d.fields(d.integer(16), d.integer(16), d.integer(16), d.name())
	case "NAPTR":
		return d.fields(d.integer(16), d.integer(16), d.quoted(255), d.quoted(255), d.quoted(255), d.name())
	case "TXT", "SPF":
		d.require(len(d.tokens) > 0)
		var texts []string
		for len(d.tokens) > 0 {
			texts = append(texts, d.quoted(255))
		}
		return d.fields(texts...)
	case "CAA":
		flags, tag := d.integer(8), string(d.bytes())
		d.require(tag != "" && len(tag) <= 255 && strings.IndexFunc(tag, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r|0x20 >= 'a' && r|0x20 <= 'z')
		}) < 0)
		return d.fields(flags, tag, d.quoted(maxText))
	case "SSHFP":
		algorithm, kind := d.integer(8), d.integer(8)
		return d.fields(algorithm, kind, d.hexadecimal(map[string]int{"1": 20, "2": 32}[kind]))
	case "TLSA":
		usage, selector, matching := d.integer(8), d.integer(8), d.integer(8)
		return d.fields(usage, selector, matching, d.hexadecimal(map[string]int{"1": 32, "2": 64}[matching]))
	case "CERT":
		return d.certificate()
	case "SVCB", "HTTPS":
		return d.serviceBinding()
	default:
		d.failed = true
		return ""
	}
}

func readAddress(text string, wantIPv4 bool) (netip.Addr, bool) {
	address, err := netip.ParseAddr(text)
	return address, err == nil && address.Is4() == wantIPv4 && address.Zone() == ""
}

func addressText(address netip.Addr) string {
	if !address.Is6() {
		return address.String()
	}
	if raw := address.As16(); [12]byte(raw[:12]) == [12]byte{} && raw[12]|raw[13] != 0 {
		// Go shortens the embedded IPv4 address as well.
		return "::" + netip.AddrFrom4([4]byte(raw[12:])).String()
	}
	return address.String()
}

const maxText = 65535

func (d *fileData) soa() fileSOA {
	d.name()
	contact := strings.TrimSuffix(d.name(), ".")
	soa := fileSOA{email: mailbox(contact)}
	soa.serial, _ = strconv.ParseInt(d.integer(32), 10, 64)
	for _, field := range []*int64{&soa.refresh, &soa.retry, &soa.expire, &soa.minimum} {
		ttl, ok := readFileTTL(d.word())
		d.require(ok)
		*field = ttl
	}
	return soa
}

// mailbox reads the contact of a SOA record. The first dot that is not
// escaped stands for the @.
func mailbox(contact string) string {
	labels := splitLabels(contact)
	local := strings.ReplaceAll(labels[0], `\.`, ".")
	if len(labels) == 1 {
		return local
	}
	return local + "@" + strings.Join(labels[1:], ".")
}

func (d *fileData) fields(fields ...string) string { return strings.Join(fields, " ") }

func (d *fileData) require(valid bool) { d.failed = d.failed || !valid }

func (d *fileData) take() fileToken {
	if len(d.tokens) == 0 {
		d.failed = true
		return fileToken{}
	}
	token := d.tokens[0]
	d.tokens = d.tokens[1:]
	return token
}

func (d *fileData) word() string {
	token := d.take()
	d.require(!token.quoted && token.text != "")
	return token.text
}

func (d *fileData) name() string {
	name, err := readFileName(d.take(), d.origin)
	d.require(err == nil)
	return name.String()
}

func (d *fileData) integer(bits int) string {
	text := d.word()
	number, err := strconv.ParseUint(text, 10, bits)
	d.require(err == nil && isDigits(text))
	return strconv.FormatUint(number, 10)
}

func (d *fileData) bytes() []byte {
	raw, ok := unescape(d.take().text)
	d.require(ok)
	return raw
}

func (d *fileData) quoted(maximum int) string {
	raw := d.bytes()
	d.require(len(raw) <= maximum)
	return `"` + escape(raw, `"\`, ' ') + `"`
}

// hexadecimal joins the remaining words. A length of zero allows any.
func (d *fileData) hexadecimal(length int) string {
	var digits strings.Builder
	d.require(len(d.tokens) > 0)
	for len(d.tokens) > 0 {
		digits.WriteString(d.word())
	}
	raw, err := hex.DecodeString(digits.String())
	d.require(err == nil && (length == 0 || len(raw) == length))
	var chunks []string
	for chunk := range slices.Chunk(raw, 64) {
		chunks = append(chunks, hex.EncodeToString(chunk))
	}
	return strings.Join(chunks, " ")
}
