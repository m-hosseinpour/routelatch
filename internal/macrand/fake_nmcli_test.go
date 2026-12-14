package macrand

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	testUUID   = "11111111-2222-3333-4444-555555555555"
	testDevice = "wlan0"
	testPerm   = "AA:BB:CC:DD:EE:01"
)

// TestNmcliHelper is the fake nmcli executable. A small shell wrapper points
// at this test binary; the helper handles one command and exits.
func TestNmcliHelper(t *testing.T) {
	if os.Getenv("MACRAND_FAKE_SELF") == "" {
		return
	}
	os.Exit(fakeNmcli())
}

func fakeNmcli() int {
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	state := os.Getenv("MACRAND_FAKE_STATE")
	if state == "" {
		fmt.Fprintln(os.Stderr, "fake nmcli: MACRAND_FAKE_STATE is not set")
		return 2
	}
	appendCall(state, args)

	if takeFailure(state, "sleep") {
		time.Sleep(3 * time.Second)
	}

	switch {
	case len(args) >= 6 && args[0] == "-t" && args[1] == "-f":
		if takeFailure(state, "active") {
			fmt.Fprintln(os.Stderr, "fake nmcli: active list failed")
			return 1
		}
		fmt.Print(readState(state, "active"))
		return 0
	case len(args) >= 2 && args[0] == "general" && args[1] == "permissions":
		if takeFailure(state, "permissions") {
			fmt.Fprintln(os.Stderr, "fake nmcli: permissions failed")
			return 1
		}
		fmt.Print(readState(state, "permissions"))
		return 0
	case len(args) >= 3 && args[0] == "-g":
		return fakeGet(state, args[1], args[2:])
	case len(args) >= 2 && args[0] == "connection":
		return fakeConnection(state, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "fake nmcli: unsupported command %q\n", args)
		return 2
	}
}

func fakeGet(state, property string, rest []string) int {
	if len(rest) >= 3 && rest[0] == "connection" && rest[1] == "show" {
		if readState(state, "gone") != "" {
			fmt.Fprintln(os.Stderr, "fake nmcli: no such connection")
			return 1
		}
		switch property {
		case "802-11-wireless.cloned-mac-address", "802-3-ethernet.cloned-mac-address":
			fmt.Print(readState(state, "profile"))
		default:
			fmt.Print("")
		}
		return 0
	}
	if len(rest) >= 3 && rest[0] == "device" && rest[1] == "show" {
		switch property {
		case "GENERAL.HWADDR":
			fmt.Print(readState(state, "live"))
		case "GENERAL.NM-MANAGED":
			fmt.Print(readStateDefault(state, "managed", "yes"))
		case "GENERAL.DBUS-PATH":
			fmt.Print("/org/freedesktop/NetworkManager/Devices/1")
		case "IP4.GATEWAY,IP6.GATEWAY":
			fmt.Printf("%s\n\n", readState(state, "gateway"))
		default:
			fmt.Print("")
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "fake nmcli: unsupported get %q %q\n", property, rest)
	return 2
}

func fakeConnection(state string, args []string) int {
	if len(args) >= 2 && args[0] == "modify" {
		if takeFailure(state, "modify") {
			fmt.Fprintln(os.Stderr, "fake nmcli: modify failed")
			return 1
		}
		if len(args) != 4 {
			fmt.Fprintln(os.Stderr, "fake nmcli: modify needs four arguments")
			return 2
		}
		value := args[3]
		if value == "" {
			_ = os.Remove(filepath.Join(state, "profile"))
		} else {
			writeState(state, "profile", value)
		}
		return 0
	}
	if len(args) == 2 && args[0] == "up" {
		if takeFailure(state, "up") {
			fmt.Fprintln(os.Stderr, "fake nmcli: activation failed")
			return 1
		}
		if readState(state, "sticky") != "" {
			// Simulate an activation that leaves the live address unchanged.
			return 0
		}
		profile := readState(state, "profile")
		switch profile {
		case "", "preserve", "permanent":
			writeState(state, "live", readState(state, "perm"))
		default:
			if strings.Count(profile, ":") == 5 {
				writeState(state, "live", strings.ToUpper(profile))
				return 0
			}
			n, _ := strconv.Atoi(readState(state, "upcount"))
			n++
			writeState(state, "upcount", strconv.Itoa(n))
			writeState(state, "live", fmt.Sprintf("02:00:00:00:%02X:%02X", n/256, n%256))
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "fake nmcli: unsupported connection command %q\n", args)
	return 2
}

// fake harness -------------------------------------------------------------

type fakeState struct {
	dir string
}

func newFakeState(t *testing.T) (*Client, fakeState) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "nmcli")
	// GORACE keeps the re-executed test binary from paying the race runtime's
	// one-second exit sleep on every fake call.
	body := "#!/bin/sh\nGORACE=atexit_sleep_ms=0\nexport GORACE\nexec \"$MACRAND_FAKE_SELF\" -test.run '^TestNmcliHelper$' -- \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MACRAND_FAKE_SELF", os.Args[0])
	t.Setenv("MACRAND_FAKE_STATE", stateDir)

	client := &Client{
		Path:    script,
		Timeout: 5 * time.Second,
		PermanentHWAddr: func(_ context.Context, device string, kind Kind, _ string) string {
			_ = kind
			_ = device
			return readState(stateDir, "perm")
		},
		RouteGet: func(_ context.Context) (string, error) {
			return "1.1.1.1 via 192.168.1.1 dev " + testDevice + " src 192.168.1.10 uid 1000", nil
		},
	}
	return client, fakeState{dir: stateDir}
}

func (s fakeState) set(t *testing.T, name, value string) {
	t.Helper()
	writeState(s.dir, name, value)
}

func (s fakeState) profile(t *testing.T) string {
	t.Helper()
	return readState(s.dir, "profile")
}

func (s fakeState) live(t *testing.T) string {
	t.Helper()
	return readState(s.dir, "live")
}

func (s fakeState) failOnce(t *testing.T, op string) {
	t.Helper()
	writeState(s.dir, "fail", op)
}

func (s fakeState) calls(t *testing.T) []string {
	t.Helper()
	raw := readState(s.dir, "calls")
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if line == "" {
			continue
		}
		out = append(out, strings.ReplaceAll(line, "\x1f", " "))
	}
	return out
}

func (s fakeState) hasCall(t *testing.T, want string) bool {
	t.Helper()
	for _, c := range s.calls(t) {
		if c == want {
			return true
		}
	}
	return false
}

func (s fakeState) countCalls(t *testing.T, prefix string) int {
	t.Helper()
	n := 0
	for _, c := range s.calls(t) {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func setupWiFi(t *testing.T, state fakeState, profile string) {
	t.Helper()
	state.set(t, "active", testUUID+":home wifi:wifi:"+testDevice+"\n")
	state.set(t, "profile", profile)
	state.set(t, "live", testPerm)
	state.set(t, "perm", testPerm)
	state.set(t, "managed", "yes")
	state.set(t, "gateway", "192.168.1.1")
	state.set(t, "permissions", "PERMISSION VALUE\n"+
		"org.freedesktop.NetworkManager.settings.modify.own    yes\n"+
		"org.freedesktop.NetworkManager.settings.modify.system yes\n")
}

func readState(dir, name string) string {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(raw), "\n")
}

func readStateDefault(dir, name, fallback string) string {
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		return fallback
	}
	return readState(dir, name)
}

func writeState(dir, name, value string) {
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600)
}

func appendCall(dir string, args []string) {
	f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.Join(args, "\x1f") + "\n")
}

// takeFailure consumes an injected one-shot failure so rollback can succeed.
func takeFailure(dir, op string) bool {
	path := filepath.Join(dir, "fail")
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) != op {
		return false
	}
	_ = os.Remove(path)
	return true
}
