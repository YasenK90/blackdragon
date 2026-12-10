// Package privacy is the tokenizing privacy gateway: it replaces sensitive values
// (private/public IPs, hostnames, URLs, emails) with deterministic placeholders
// before a cloud model ever sees them, and rehydrates them only where that is
// safe. Ported in behaviour from Dark-Moon's mcp/src/privacy vault+gateway (the
// portable core; the full shell-position analyser is deferred).
//
// Policy is DEGRADE by default: a value in an exfiltration-sink position is left
// as its meaningless placeholder (the command still runs) rather than refused.
package privacy

import (
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
)

// Category is a tokenizable class of value.
type Category string

const (
	CatIPPrivate    Category = "IP_PRIVATE"
	CatIPPublic     Category = "IP_PUBLIC"
	CatHostInternal Category = "HOST_INTERNAL"
	CatDomain       Category = "DOMAIN"
	CatURL          Category = "URL"
	CatEmail        Category = "EMAIL"
	CatPath         Category = "PATH"
	CatUser         Category = "USER" // register-only, never auto-detected
	CatCred         Category = "CRED" // register-only, never auto-detected
)

// DefaultCategories is the auto-detect boundary (USER/CRED are register-only).
var DefaultCategories = []Category{
	CatURL, CatEmail, CatIPPrivate, CatIPPublic, CatHostInternal, CatDomain, CatPath,
}

var (
	urlRe   = regexp.MustCompile(`\bhttps?://[^\s"'<>` + "`" + `|\\]+`)
	emailRe = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	// cidrV4Re must match BEFORE ipv4Re so an address/prefix is tokenized as a whole.
	cidrV4Re = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)/\d{1,2}\b`)
	ipv4Re   = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	// IPv6: a run containing at least two colons (covers ::1, fe80::1, 2001:db8::1).
	ipv6Re = regexp.MustCompile(`\[[0-9a-fA-F:]+\]|\b(?:[0-9a-fA-F]{0,4}:){2,}[0-9a-fA-F]{0,4}\b`)
	// host.internal style names the tokenizer treats as internal hosts.
	hostInternalRe = regexp.MustCompile(`\b[a-z0-9][a-z0-9\-]*\.(?:internal|local|corp|lan|intra)\b`)
	placeholderRe  = regexp.MustCompile(`\b(?:IP_PRIVATE|IP_PUBLIC|HOST_INTERNAL|DOMAIN|URL|EMAIL|PATH|USER|CRED)_\d{3,}\b`)
)

// Vault is one session's value→placeholder map (deterministic + reversible).
type Vault struct {
	mu       sync.Mutex
	cats     map[Category]bool
	byHash   map[string]string // value -> placeholder
	byPh     map[string]string // placeholder -> value
	counters map[Category]int
}

// NewVault builds a vault with the given auto-detect categories.
func NewVault(cats []Category) *Vault {
	set := map[Category]bool{}
	for _, c := range cats {
		set[c] = true
	}
	return &Vault{cats: set, byHash: map[string]string{}, byPh: map[string]string{}, counters: map[Category]int{}}
}

// Register maps value to a deterministic <CATEGORY>_NNN placeholder. An empty
// value or a value that is itself only a placeholder is returned unchanged.
func (v *Vault) Register(value string, c Category) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return value
	}
	if placeholderRe.MatchString(value) && len(placeholderRe.FindString(value)) == len(value) {
		return value // already a placeholder
	}
	key := string(c) + "\x00" + value
	v.mu.Lock()
	defer v.mu.Unlock()
	if ph, ok := v.byHash[key]; ok {
		return ph
	}
	v.counters[c]++
	ph := fmt.Sprintf("%s_%03d", c, v.counters[c])
	v.byHash[key] = ph
	v.byPh[ph] = value
	return ph
}

// Rehydrate returns the real value for a placeholder.
func (v *Vault) Rehydrate(ph string) (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	val, ok := v.byPh[ph]
	return val, ok
}

// Tokenize auto-detects and replaces sensitive values in free text, then returns
// the text with placeholders. Loopback/link-local values are left alone.
func (v *Vault) Tokenize(text string) string {
	out := text
	if v.on(CatURL) {
		out = urlRe.ReplaceAllStringFunc(out, func(u string) string {
			return v.Register(canon(u), CatURL)
		})
	}
	if v.on(CatEmail) {
		out = emailRe.ReplaceAllStringFunc(out, func(e string) string {
			return v.Register(e, CatEmail)
		})
	}
	if v.on(CatIPPrivate) || v.on(CatIPPublic) {
		// CIDR whole first (register the full value so rehydrate yields the CIDR),
		// then plain IPv4, then IPv6.
		out = cidrV4Re.ReplaceAllStringFunc(out, func(c string) string {
			return v.tokenizeCIDR(c)
		})
		out = ipv4Re.ReplaceAllStringFunc(out, func(ip string) string {
			return v.tokenizeIP(ip)
		})
		out = ipv6Re.ReplaceAllStringFunc(out, func(ip string) string {
			return v.tokenizeIPv6(ip)
		})
	}
	if v.on(CatHostInternal) {
		out = hostInternalRe.ReplaceAllStringFunc(out, func(h string) string {
			return v.Register(h, CatHostInternal)
		})
	}
	return out
}

func (v *Vault) tokenizeIP(ip string) string {
	addr := net.ParseIP(ip)
	if addr == nil {
		return ip
	}
	if addr.IsLoopback() || addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return ip // not customer data
	}
	if addr.IsPrivate() {
		if v.on(CatIPPrivate) {
			return v.Register(ip, CatIPPrivate)
		}
		return ip
	}
	if v.on(CatIPPublic) {
		return v.Register(ip, CatIPPublic)
	}
	return ip
}

// RegisterCredentials tokenizes values that look like secrets: an explicit
// password=... / password: ... form. Register-only categories are never
// auto-detected from tool output — this is the deliberate, narrow credential path.
func (v *Vault) RegisterCredentials(text string) string {
	credRe := regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|apikey)\s*[:=]\s*("?)([^\s"'&]+)("?)`)
	return credRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := credRe.FindStringSubmatch(m)
		if len(sub) < 3 || sub[3] == "" {
			return m
		}
		ph := v.Register(sub[3], CatCred)
		return strings.Replace(m, sub[3], ph, 1)
	})
}

func (v *Vault) on(c Category) bool { return v.cats[c] }

func canon(u string) string { return strings.TrimRight(u, ".,;)") }

// Held is a placeholder withheld from rehydration because its position is an
// exfiltration sink.
type Held struct {
	Placeholder string
	Category    Category
	Reason      string
}

// dataSinkRe matches a data-sending flag whose argument is a request body.
var dataSinkRe = regexp.MustCompile(`(?i)(?:^|\s)(?:-d|--data|--data-binary|--data-raw|-F|--form|--form-string)(?:\s+|=)`)

// RehydrateForCommand rehydrates placeholders in a shell command, EXCEPT those
// whose position is an exfiltration sink. The default DEGRADE policy leaves the
// placeholder in place (the command still runs); the returned Held list names what
// was withheld. A secret (CRED) in a data-sending body toward a host is the sink.
func (v *Vault) RehydrateForCommand(cmd string) (string, []Held) {
	var held []Held
	// Split the command into the data-sink span (from a -d/-F flag to the end of its
	// quoted argument) and everything else. A CRED placeholder inside a data span is
	// withheld; everything else rehydrates.
	sinkSpans := dataSpans(cmd)

	out := placeholderRe.ReplaceAllStringFunc(cmd, func(ph string) string {
		val, ok := v.Rehydrate(ph)
		if !ok {
			return ph
		} else {
			_ = val
		}
		cat := categoryOfPlaceholder(ph)
		if cat == CatCred && inSpans(cmd, ph, sinkSpans) {
			held = append(held, Held{Placeholder: ph, Category: cat, Reason: "secret in a data-sending body (exfiltration sink)"})
			return ph // DEGRADE: leave the meaningless placeholder
		}
		return val
	})
	return out, held
}

// dataSpans returns [start,end) byte ranges of command spans that begin at a
// data-sending flag (a request body argument).
func dataSpans(cmd string) [][2]int {
	var spans [][2]int
	for _, m := range dataSinkRe.FindAllStringIndex(cmd, -1) {
		start := m[0]
		// Extend to the end of the following quoted token or whitespace-bounded arg.
		rest := cmd[m[1]:]
		end := m[1] + spanLen(rest)
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

// spanLen returns the length of the argument token at the start of s, honouring a
// leading quote.
func spanLen(s string) int {
	if s == "" {
		return 0
	}
	if q := s[0]; q == '\'' || q == '"' {
		if i := strings.IndexByte(s[1:], q); i >= 0 {
			return i + 2
		}
		return len(s)
	}
	for i, r := range s {
		if r == ' ' || r == '\t' {
			return i
		}
	}
	return len(s)
}

func inSpans(cmd, ph string, spans [][2]int) bool {
	idx := strings.Index(cmd, ph)
	if idx < 0 {
		return false
	}
	for _, sp := range spans {
		if idx >= sp[0] && idx < sp[1] {
			return true
		}
	}
	return false
}

func categoryOfPlaceholder(ph string) Category {
	if i := strings.LastIndex(ph, "_"); i > 0 {
		return Category(ph[:i])
	}
	return ""
}

// tokenizeCIDR registers the whole CIDR value, deciding the category from its IP.
func (v *Vault) tokenizeCIDR(cidr string) string {
	ip := cidr
	if i := strings.IndexByte(cidr, '/'); i > 0 {
		ip = cidr[:i]
	}
	cat := CatIPPublic
	if addr := net.ParseIP(ip); addr != nil && (addr.IsPrivate() || addr.IsLoopback()) {
		if addr.IsLoopback() {
			return cidr // not customer data
		}
		cat = CatIPPrivate
	}
	if !v.on(cat) {
		return cidr
	}
	return v.Register(cidr, cat)
}

// tokenizeIPv6 registers an IPv6 literal (brackets stripped) unless it is loopback
// or unspecified.
func (v *Vault) tokenizeIPv6(raw string) string {
	ip := strings.Trim(raw, "[]")
	ip = strings.TrimSuffix(ip, "%") // strip a zone like fe80::1%eth0
	if i := strings.IndexByte(ip, '%'); i > 0 {
		ip = ip[:i]
	}
	addr := net.ParseIP(ip)
	if addr == nil {
		return raw
	}
	if addr.IsLoopback() || addr.IsUnspecified() {
		return raw // ::1 / :: are not customer data
	}
	cat := CatIPPublic
	if addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		cat = CatIPPrivate
	}
	if !v.on(cat) {
		return raw
	}
	ph := v.Register(ip, cat)
	if strings.HasPrefix(raw, "[") {
		return "[" + ph + "]"
	}
	return ph
}
