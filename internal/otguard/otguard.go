// Package otguard refuses a shell command that sends bytes to an industrial
// process-protocol port (Modbus, S7comm, EtherNet/IP, DNP3, IEC-104, BACnet, KNX,
// OPC UA, PROFINET, DoIP, SOME/IP, DDS, Niagara Fox), while permitting
// identification reads and payload-free port discovery.
//
// Ported in behaviour from Dark-Moon's mcp/src/execution_guard_otport.py
// (audit F2 / AN-12). This is the core slice: destination extraction from URLs,
// host:port forms, port options, raw-client positional ports, and /dev/tcp|udp
// redirections, plus the documented exemptions. It is a reduction of risk on
// analysable commands, not a proof of safety (a destination built at run time
// from data the guard cannot see passes — stated, not hidden).
package otguard

import (
	"regexp"
	"strconv"
	"strings"
)

// Decision is the guard's verdict on one command.
type Decision struct {
	Refused bool
	Reason  string
	Port    int  // the offending port, when Refused
	UDPOnly bool // the offending port is a UDP-only process protocol (TCP client exempt)
}

// otPorts maps an industrial process-protocol port to its name.
var otPorts = map[int]string{
	502: "Modbus/TCP", 102: "S7comm / ISO-TSAP", 44818: "EtherNet/IP",
	20000: "DNP3", 2404: "IEC 60870-5-104", 47808: "BACnet/IP", 3671: "KNXnet/IP",
	4840: "OPC UA", 34962: "PROFINET RT", 34963: "PROFINET RT", 34964: "PROFINET CM",
	13400: "DoIP", 29536: "socketcand", 30490: "SOME/IP", 15118: "ISO 15118 SDP",
	7400: "DDS/RTPS discovery", 7401: "DDS/RTPS user", 1911: "Niagara Fox", 4911: "Niagara Fox over TLS",
}

// sharedITPorts are OT-registered numbers that are also ordinary IT ports; a typed
// SSH/HTTP client on them speaks IT, not the process protocol.
var sharedITPorts = map[int]bool{2222: true, 20000: true}

// udpOnlyPorts are carried over UDP only; a TCP connection delivers no process frame.
var udpOnlyPorts = map[int]bool{47808: true, 3671: true, 15118: true, 7400: true, 7401: true, 30490: true}

// urlDefaultPort maps a scheme to the port it implies when none is written.
var urlDefaultPort = map[string]int{
	"opc.tcp": 4840, "modbus": 502, "modbus-tcp": 502, "s7": 102, "iso-on-tcp": 102,
	"dnp3": 20000, "bacnet": 47808,
}

var (
	urlRe     = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*)://(?:[^@/\s]*@)?(\[[0-9a-f:.]+\]|[^:/\s?#]+)(?::(\d{1,5}))?`)
	colonPort = regexp.MustCompile(`:([0-9]{1,5})(?:[^0-9A-Za-z]|$)`)
	devTCP    = regexp.MustCompile(`/dev/(tcp|udp)/[^/\s]+/(\d{1,5})`)
	portOptRe = regexp.MustCompile(`(?i)(?:^|\s)(?:-p|--port|-port|--ports|-ports|--dport|--dst-port)\s*[= ]?\s*([0-9,\-]{1,32})\b`)
	portLit   = regexp.MustCompile(`(?:^|[^0-9A-Za-z_.\-$])(502|102|44818|20000|2404|47808|3671|4840|3496[234]|13400|29536|30490|15118|740[01]|1911|4911)(?:[^0-9A-Za-z_.\-]|$)`)
)

// hasDestinationIntent reports whether the command looks like it names a network
// destination (a connect-style tool, a host:port form, a URL, a /dev/tcp redirect,
// or a shell variable in a host position). Only then does an unattributed OT-port
// literal indicate a real, unanalysable emission worth failing closed on.
func hasDestinationIntent(cmd string) bool {
	low := strings.ToLower(cmd)
	for _, word := range []string{"connect", "nc ", "ncat", "netcat", "telnet", "socat", "curl ", "wget ",
		"ssh ", "scp ", "rsync ", "mysql ", "psql ", "redis-cli", "/dev/tcp", "/dev/udp", "http://", "https://", "://"} {
		if strings.Contains(low, word) {
			return true
		}
	}
	// A shell variable or command substitution in a host position is unanalysable.
	if strings.ContainsAny(cmd, "$`") {
		return true
	}
	return false
}

// hostLikePrefix reports whether the token immediately before the colon at index
// colon looks like a host or proto tag, not an arbitrary word. A host has a dot,
// is an IP/CIDR, is bracketed, or is a known proto tag (tcp/udp/opc.tcp/etc.). This
// lets `10.0.0.5:502`, `[::1]:502`, `TCP:host:502` be treated as destinations while
// `version:4840` / `timeout:502` are not.
func hostLikePrefix(s string, colon int) bool {
	// Walk back over the token chars before the colon.
	j := colon
	for j > 0 && isHostTokByte(s[j-1]) {
		j--
	}
	tok := s[j:colon]
	if tok == "" {
		return false
	}
	low := strings.ToLower(tok)
	switch low {
	case "tcp", "udp", "http", "https", "telnet", "opc.tcp", "modbus", "s7", "dnp3":
		return true
	}
	// A dotted host, an IP, or a bracketed literal.
	if strings.ContainsAny(tok, ".") || strings.HasPrefix(tok, "[") {
		return true
	}
	return false
}

func isHostTokByte(b byte) bool {
	return b == '.' || b == '[' || b == ']' || b == ':' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// rawClients are tools whose positional argument is host then port (no scheme).
var rawClients = map[string]bool{"nc": true, "ncat": true, "netcat": true, "telnet": true, "socat": true}
var sshes = map[string]bool{"ssh": true, "scp": true, "sftp": true}

// Classify decides whether a command must be refused.
func Classify(cmd string) Decision {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return Decision{}
	}
	prog := baseProg(fields[0])

	// zgrab2: refuse the dnp3 module (it can evict a live master); identification
	// modules on their own port are allowed.
	if prog == "zgrab2" && len(fields) > 1 {
		mod := fields[1]
		if mod == "dnp3" {
			return Decision{Refused: true, Reason: "zgrab2 dnp3 can evict a live DNP3 master", Port: 20000}
		}
		if identModules[mod] {
			return Decision{}
		}
	}

	// Port discovery with no application payload is not an emission: allow.
	if isPayloadFreeDiscovery(prog, fields) {
		return Decision{}
	}

	udpFlag := hasAny(fields, "-u", "--udp", "-U")
	typed := isTypedITClient(prog, cmd)

	// 1) URLs (explicit or scheme-default port).
	for _, m := range urlRe.FindAllStringSubmatch(cmd, -1) {
		scheme := strings.ToLower(m[1])
		port := 0
		if m[3] != "" {
			port, _ = strconv.Atoi(m[3])
		} else if dp, ok := urlDefaultPort[scheme]; ok {
			port = dp
		}
		if port == 0 {
			continue
		}
		if d, refuse := judge(port, udpFlag, typed, scheme); refuse {
			return d
		}
	}

	// 2) /dev/tcp|udp/host/port redirections.
	for _, m := range devTCP.FindAllStringSubmatch(cmd, -1) {
		port, _ := strconv.Atoi(m[2])
		isUDP := strings.EqualFold(m[1], "udp")
		if otPorts[port] != "" {
			return Decision{Refused: true, Reason: "raw socket emission to " + otPorts[port], Port: port, UDPOnly: udpOnlyPorts[port]}
		}
		_ = isUDP
	}

	// 3) Explicit port options (-p/--port …).
	for _, m := range portOptRe.FindAllStringSubmatch(cmd, -1) {
		for _, port := range portsOfList(m[1]) {
			if d, refuse := judge(port, udpFlag, typed, ""); refuse {
				return d
			}
		}
	}

	// 4) A ":port" that follows a HOST-like token (an IP, a dotted name, a bracket,
	// or a proto tag like TCP:) is a destination; a ":port" after an arbitrary word
	// (a config key "version:4840") is data. Only destination forms are judged, so
	// `grep 'version:4840'` passes while `socat TCP:h:p` and `curl h:502` are caught.
	for _, loc := range colonPort.FindAllStringSubmatchIndex(cmd, -1) {
		if !hostLikePrefix(cmd, loc[0]) {
			continue
		}
		port, _ := strconv.Atoi(cmd[loc[2]:loc[3]])
		if d, refuse := judge(port, udpFlag, typed, ""); refuse {
			return d
		}
	}

	// 5) Raw clients: positional host port.
	if rawClients[prog] {
		for i := 1; i < len(fields); i++ {
			if port, err := strconv.Atoi(fields[i]); err == nil && otPorts[port] != "" {
				if d, refuse := judge(port, udpFlag, false, ""); refuse {
					return d
				}
			}
		}
	}

	// 6) Fail closed ONLY when the command both references an OT-port literal AND
	// carries a destination-indicating token whose address we could not resolve (a
	// variable, an unparsed host). A port number that is merely data (a sed
	// replacement, a duration "502ms", a config value) is not an emission and must
	// pass. The earlier passes already catch a literal in a real destination.
	if hasDestinationIntent(cmd) {
		for _, m := range portLit.FindAllStringSubmatch(cmd, -1) {
			port, _ := strconv.Atoi(m[1])
			if otPorts[port] == "" {
				continue
			}
			if typed && (sharedITPorts[port] || (udpOnlyPorts[port] && !udpFlag)) {
				continue
			}
			return Decision{Refused: true, Reason: "command sends to " + otPorts[port] + " with a destination that cannot be analysed (fail-closed)", Port: port, UDPOnly: udpOnlyPorts[port]}
		}
	}

	return Decision{}
}

var identModules = map[string]bool{"modbus": true, "siemens": true, "bacnet": true, "fox": true}

// judge decides one concrete (port, context). Returns the decision and whether it refuses.
func judge(port int, udpFlag, typed bool, scheme string) (Decision, bool) {
	name := otPorts[port]
	if name == "" {
		return Decision{}, false
	}
	// Shared IT ports: a typed SSH/HTTP client speaks IT, not the process protocol.
	if sharedITPorts[port] && typed {
		return Decision{}, false
	}
	// UDP-only process protocol: a TCP (non -u) client cannot deliver a frame.
	if udpOnlyPorts[port] && !udpFlag {
		return Decision{}, false
	}
	return Decision{Refused: true, Reason: "emission to " + name + " port", Port: port, UDPOnly: udpOnlyPorts[port]}, true
}

// isPayloadFreeDiscovery reports whether the command is a port scan with no
// application payload (naabu/nmap, or a connect-only nc -z).
func isPayloadFreeDiscovery(prog string, fields []string) bool {
	switch prog {
	case "naabu", "nmap", "masscan":
		return true
	case "nc", "ncat", "netcat":
		return hasAny(fields, "-z", "--zero") && !hasAny(fields, "-u", "--udp") || hasAny(fields, "-z")
	}
	return false
}

// isTypedITClient reports whether the command uses a program whose protocol is
// unambiguously IT (SSH/HTTP(S)) when pointed at a shared/UDP port.
func isTypedITClient(prog, cmd string) bool {
	if sshes[prog] {
		return true
	}
	if prog == "curl" || prog == "wget" {
		// Only an http(s) URL makes curl a typed HTTP client; telnet:// / gopher://
		// are raw emitters.
		low := strings.ToLower(cmd)
		if strings.Contains(low, "http://") || strings.Contains(low, "https://") {
			return true
		}
	}
	if prog == "zgrab2" {
		return true
	}
	return false
}

func baseProg(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func portsOfList(v string) []int {
	var out []int
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if lo, hi, ok := strings.Cut(part, "-"); ok {
			l, e1 := strconv.Atoi(lo)
			h, e2 := strconv.Atoi(hi)
			if e1 == nil && e2 == nil && l <= h {
				for p := range otPorts {
					if p >= l && p <= h {
						out = append(out, p)
					}
				}
			}
			continue
		}
		if p, err := strconv.Atoi(part); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func hasAny(fields []string, want ...string) bool {
	for _, f := range fields {
		for _, w := range want {
			if f == w {
				return true
			}
		}
	}
	return false
}
