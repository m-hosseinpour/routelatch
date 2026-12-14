package main

import (
	"strings"
	"testing"

	"routelatch/internal/contract"
)

func TestUpdateCLIParsingAndStatusShape(t *testing.T) {
	dir := startInProcess(t)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"update"}, "update needs status"},
		{[]string{"update", "install"}, "update install needs xray or sing-box"},
		{[]string{"update", "install", "bogus"}, "update install needs xray or sing-box"},
	} {
		got := runCLI(t, dir, tc.args...)
		if got.code != int(contract.ExitUsage) || got.env.Command != "update" && got.env.Command != "update install" {
			t.Fatalf("%v = %d %+v, want a usage error", tc.args, got.code, got.env)
		}
		if got.env.Error == nil || !strings.Contains(got.env.Error.Message, tc.want) {
			t.Fatalf("%v error = %+v, want %q", tc.args, got.env.Error, tc.want)
		}
	}

	status := runCLI(t, dir, "update", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "update status" {
		t.Fatalf("update status = %d %+v", status.code, status.env)
	}
	data, _ := status.env.Data.(map[string]any)
	for _, key := range []string{"enabled", "auto_install", "checking", "engines"} {
		if _, ok := data[key]; !ok {
			t.Fatalf("update status has no %q key: %+v", key, data)
		}
	}
	if engines, ok := data["engines"].([]any); !ok || len(engines) != 2 {
		t.Fatalf("update status engines = %v", data["engines"])
	}

	// The same object is additive under the main status payload.
	mainStatus := runCLI(t, dir, "status")
	mainData, _ := mainStatus.env.Data.(map[string]any)
	if _, ok := mainData["update"].(map[string]any); !ok {
		t.Fatalf("status has no additive update object: %+v", mainData)
	}

	help := runCLI(t, dir, "help", "update", "install")
	if help.code != 0 || !strings.Contains(help.stderr, "update install <xray|sing-box>") {
		t.Fatalf("help update install = %d:\n%s", help.code, help.stderr)
	}
}
