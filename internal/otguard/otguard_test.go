package otguard

import "testing"

// The OT guard refuses a command that sends bytes to an industrial process
// protocol port, while permitting identification reads and payload-free
// discovery. Ported in behaviour from Dark-Moon's execution_guard_otport.py.

func TestRefusesWritesToOTPorts(t *testing.T) {
	refuses := []string{
		"nc 10.0.0.5 502",
		"ncat --send-only 10.0.0.5 20000",   // DNP3
		"socat - TCP:10.0.0.5:44818",        // EtherNet/IP
		"telnet 10.0.0.5 102",               // S7comm
		"curl telnet://10.0.0.5:502",
		"python3 -c \"import socket; s=socket.socket(); s.connect(('10.0.0.5',502)); s.send(b'x')\"",
		"bash -c 'echo > /dev/tcp/10.0.0.5/502'",
		"nc 10.0.0.5 4840",                  // OPC UA
	}
	for _, cmd := range refuses {
		if d := Classify(cmd); !d.Refused {
			t.Errorf("classify(%q) allowed; want refused (OT write)", cmd)
		}
	}
}

func TestRefusesZGrab2DNP3(t *testing.T) {
	if d := Classify("zgrab2 dnp3 -p 20000 -t 5s -f hosts.txt"); !d.Refused {
		t.Error("zgrab2 dnp3 can evict a live master; must be refused")
	}
}

func TestAllowsIdentificationReadsAndDiscovery(t *testing.T) {
	allows := []string{
		"zgrab2 modbus -p 502 -t 5s -f hosts.txt",
		"zgrab2 siemens -p 102 -f hosts.txt",
		"naabu -host 10.0.0.5 -p 502",       // SYN/CONNECT discovery, no application payload
		"nc -z 10.0.0.5 502",                // TCP connect-only scan
		"nmap -p 502 10.0.0.5",
		"curl https://example.com/",         // ordinary IT traffic
		"ssh admin@10.0.0.5",                // SSH on default port 22
		"ls -la",
	}
	for _, cmd := range allows {
		if d := Classify(cmd); d.Refused {
			t.Errorf("classify(%q) refused (%s); want allowed", cmd, d.Reason)
		}
	}
}

func TestSharedITPortsAllowTypedClients(t *testing.T) {
	// 2222/20000 are also ordinary IT ports: a typed client speaks SSH/HTTP there.
	allows := []string{
		"ssh -p 2222 admin@10.0.0.5",
		"curl https://10.0.0.5:20000/",      // HTTP, not DNP3
	}
	for _, cmd := range allows {
		if d := Classify(cmd); d.Refused {
			t.Errorf("typed IT client %q refused; want allowed", cmd)
		}
	}
}

func TestFailsClosedOnUnanalysableDestination(t *testing.T) {
	// A port literal that is present but the destination cannot be parsed: refuse.
	if d := Classify(`sh -c "nc $HOST 502"`); !d.Refused {
		t.Error("an unanalysable destination carrying an OT port literal must fail closed")
	}
}

func TestUDPOnlyPortsNotReachedByTCPClient(t *testing.T) {
	// BACnet/47808 is UDP-only; a TCP-only HTTP client cannot deliver a BACnet frame.
	if d := Classify("curl http://10.0.0.5:47808/"); d.Refused {
		t.Error("an HTTP client toward a UDP-only OT port must not be refused")
	}
}

// Regression: the guard must not refuse ordinary host-mode commands that merely
// mention an OT-port-shaped number as data (a sed replacement, a duration, a
// config value). Only a real byte-emission destination is refused.
func TestNoFalsePositiveOnPortShapedData(t *testing.T) {
	allowed := []string{
		"sed 's/x/502/' file",
		"echo 'timeout:502ms'",
		"grep 'version:4840' log",
		"awk '{print $102}' file",
	}
	for _, cmd := range allowed {
		if d := Classify(cmd); d.Refused {
			t.Errorf("classify(%q) refused (%s); it is data, not an emission", cmd, d.Reason)
		}
	}
}
