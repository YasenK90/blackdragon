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
	ipv4Re  = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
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
		out = ipv4Re.ReplaceAllStringFunc(out, func(ip string) string {
			return v.tokenizeIP(ip)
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
