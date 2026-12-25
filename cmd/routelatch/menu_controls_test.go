package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestMenuControlCommandMappings(t *testing.T) {
	cases := []struct {
		key     string
		operand string
		want    string
	}{
		{"update.status", "", "update status"},
		{"update.check", "", "update check"},
		{"update.install.xray", "", "update install xray"},
		{"update.install.singbox", "", "update install sing-box"},
		{"engine.status", "", "status"},
		{"mac.status", "", "mac status"},
		{"mac.apply.stable", "", "mac apply stable --yes"},
		{"mac.apply.random", "", "mac apply random --yes"},
		{"mac.revert", "", "mac revert --yes"},
		{"mac.reset", "", "mac reset --force --yes"},
		{"settings.updates.check", "off", "config set updates.check off"},
		{"settings.updates.auto_install", "on", "config set updates.auto_install on"},
		{"settings.privacy.tls_fragment", "on", "config set privacy.tls_fragment on"},
		{"settings.udp.failover", "off", "config set udp_failover off"},
		{"settings.engine.external", "on", "config set engine.external on"},
	}
	for _, tc := range cases {
		args, ok := menuCommand(tc.key, tc.operand, "", "")
		if !ok || strings.Join(args, " ") != tc.want {
			t.Errorf("%s mapping = %v, %v; want %q", tc.key, args, ok, tc.want)
		}
		if _, declared := menuChoiceByKey(tc.key); !declared {
			t.Errorf("%s has a mapping but no menu row", tc.key)
		}
	}
}

func TestMenuControlRowsAreGrouped(t *testing.T) {
	t.Setenv("DISPLAY", ":1")
	t.Setenv("WAYLAND_DISPLAY", "")
	want := map[string]string{
		"update.status":                 menuGroupUpdates,
		"update.check":                  menuGroupUpdates,
		"update.install.xray":           menuGroupUpdates,
		"update.install.singbox":        menuGroupUpdates,
		"update.restart":                menuGroupUpdates,
		"engine.status":                 menuGroupUpdates,
		"mac.status":                    menuGroupPrivacy,
		"mac.apply.stable":              menuGroupPrivacy,
		"mac.apply.random":              menuGroupPrivacy,
		"mac.revert":                    menuGroupPrivacy,
		"mac.reset":                     menuGroupPrivacy,
		"settings.updates.check":        menuGroupSettings,
		"settings.updates.auto_install": menuGroupSettings,
		"settings.privacy.tls_fragment": menuGroupSettings,
		"settings.udp.failover":         menuGroupSettings,
		"settings.engine.external":      menuGroupSettings,
	}
	for key, group := range want {
		choice, ok := menuChoiceByKey(key)
		if !ok || choice.Group != group {
			t.Errorf("%s group = %q, want %q", key, choice.Group, group)
		}
	}
}

func TestMenuControlUDPFailoverRowIsUnique(t *testing.T) {
	count := 0
	var key string
	for _, choice := range menuChoices() {
		if choice.Label == "UDP failover" {
			count++
			key = choice.Key
		}
	}
	if count != 1 || key != "settings.udp.failover" {
		t.Fatalf("UDP failover rows = %d (last %q), want exactly the Settings row", count, key)
	}
	args, ok := menuCommand(key, "off", "", "")
	if !ok || strings.Join(args, " ") != "config set udp_failover off" {
		t.Fatalf("UDP failover mapping = %v, %v", args, ok)
	}
}

func TestMenuDestructiveRowsConfirmAcceptAndDecline(t *testing.T) {
	cases := []struct {
		key  string
		want string
	}{
		{"update.install.xray", "update install xray"},
		{"update.install.singbox", "update install sing-box"},
		{"mac.apply.stable", "mac apply stable --yes"},
		{"mac.apply.random", "mac apply random --yes"},
		{"mac.revert", "mac revert --yes"},
		{"mac.reset", "mac reset --force --yes"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			var prompts []string
			var out, errOut bytes.Buffer
			c := &cli{
				stdout: &out, stderr: &errOut,
				confirmFn: func(_ context.Context, title string) bool {
					prompts = append(prompts, title)
					return false
				},
			}
			if args, ok := c.menuArgs(context.Background(), tc.key); ok || args != nil {
				t.Fatalf("declined %s still ran: %v, %v", tc.key, args, ok)
			}
			if len(prompts) != 1 || prompts[0] == "" {
				t.Fatalf("declined %s prompts = %v", tc.key, prompts)
			}

			c.confirmFn = func(_ context.Context, title string) bool {
				prompts = append(prompts, title)
				return true
			}
			args, ok := c.menuArgs(context.Background(), tc.key)
			if !ok || strings.Join(args, " ") != tc.want {
				t.Fatalf("accepted %s = %v, %v; want %q", tc.key, args, ok, tc.want)
			}
		})
	}
}

func TestMenuRestartIsInformationalOnly(t *testing.T) {
	var out, errOut bytes.Buffer
	c := &cli{stdout: &out, stderr: &errOut}
	if args, ok := c.menuArgs(context.Background(), "update.restart"); ok || args != nil {
		t.Fatalf("restart row produced a command: %v, %v", args, ok)
	}
	if !strings.Contains(out.String(), "Restart RouteLatch to apply") {
		t.Fatalf("restart notice = %q", out.String())
	}
}

func TestMenuDNSResolverPromptRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name  string
		input string
		ok    bool
		want  string
	}{
		{"empty", "   ", false, ""},
		{"single label", "https://localhost/dns-query", false, ""},
		{"query", "https://203.0.113.10/dns-query?x=1", false, ""},
		{"fragment", "https://203.0.113.10/dns-query#f", false, ""},
		{"userinfo", "https://user@203.0.113.10/dns-query", false, ""},
		{"plain http", "http://203.0.113.10/dns-query", false, ""},
		{"valid with surrounding space", " https://203.0.113.10:8443/doh ", true, "config set dns.resolver https://203.0.113.10:8443/doh"},
		{"valid hostname canonical path", " https://Resolver.Example:8443/a/../doh%2f ", true,
			"config set dns.resolver https://resolver.example:8443/doh%2F"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errOut bytes.Buffer
			c := &cli{
				stderr: &errOut,
				inputFn: func(_ context.Context, _ string, value *string) error {
					*value = tc.input
					return nil
				},
			}
			args, ok := c.menuArgs(context.Background(), "dns.resolver")
			if ok != tc.ok {
				t.Fatalf("menuArgs = %v, %v; want ok=%t", args, ok, tc.ok)
			}
			if tc.ok {
				if strings.Join(args, " ") != tc.want {
					t.Fatalf("valid resolver args = %v, want %q", args, tc.want)
				}
				return
			}
			if len(args) != 0 {
				t.Fatalf("invalid resolver produced a command: %v", args)
			}
			if !strings.Contains(errOut.String(), "https:// URL with an IP-literal or hostname host") {
				t.Fatalf("invalid resolver prompt error = %q", errOut.String())
			}
			if strings.TrimSpace(tc.input) != "" && strings.Contains(errOut.String(), tc.input) {
				t.Fatalf("prompt error echoed the rejected input: %q", errOut.String())
			}
		})
	}
}

func TestMenuDNSServerNamePromptAndMapping(t *testing.T) {
	if args, ok := menuCommand("dns.resolver_server_name", "doh.example", "", ""); !ok ||
		strings.Join(args, " ") != "config set dns.resolver_server_name doh.example" {
		t.Fatalf("server-name mapping = %v, %v", args, ok)
	}
	choice, ok := menuChoiceByKey("dns.resolver_server_name")
	if !ok || choice.Group != menuGroupRuntime || !strings.Contains(choice.Label, "server name") {
		t.Fatalf("server-name row = %+v, %v", choice, ok)
	}
	cases := []struct {
		name  string
		input string
		ok    bool
		want  string
	}{
		{"canonical hostname", " DoH.Example ", true, "config set dns.resolver_server_name doh.example"},
		{"explicit clear", "", true, "config set dns.resolver_server_name "},
		{"whitespace clear", "   ", true, "config set dns.resolver_server_name "},
		{"ip literal", "203.0.113.10", false, ""},
		{"bad name", "bad_name.example", false, ""},
		{"single label", "localhost", false, ""},
		{"trailing dot", "doh.example.", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errOut bytes.Buffer
			c := &cli{
				stderr: &errOut,
				inputFn: func(_ context.Context, _ string, value *string) error {
					*value = tc.input
					return nil
				},
			}
			args, ok := c.menuArgs(context.Background(), "dns.resolver_server_name")
			if ok != tc.ok {
				t.Fatalf("menuArgs = %v, %v; want ok=%t", args, ok, tc.ok)
			}
			if tc.ok {
				if strings.Join(args, " ") != tc.want {
					t.Fatalf("server-name args = %v, want %q", args, tc.want)
				}
				if len(args) != 4 || (strings.TrimSpace(tc.input) == "" && args[3] != "") {
					t.Fatalf("server-name clear args = %v, want empty operand", args)
				}
				return
			}
			if len(args) != 0 {
				t.Fatalf("invalid server name produced a command: %v", args)
			}
			if !strings.Contains(errOut.String(), "DNS hostname") {
				t.Fatalf("server-name prompt error = %q", errOut.String())
			}
			if strings.TrimSpace(tc.input) != "" && strings.Contains(errOut.String(), tc.input) {
				t.Fatalf("server-name prompt echoed rejected input: %q", errOut.String())
			}
		})
	}
}
