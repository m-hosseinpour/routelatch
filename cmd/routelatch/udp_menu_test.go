package main

import (
	"strings"
	"testing"

	"routelatch/internal/contract"
)

func TestUDPMenuEntriesAndCommandMapping(t *testing.T) {
	labels := map[string]string{}
	for _, choice := range menuChoices() {
		labels[choice.Key] = choice.Label
	}
	if labels["udp.status"] != "UDP status" {
		t.Fatalf("udp.status menu label = %q", labels["udp.status"])
	}
	if labels["udp.mode"] != "UDP mode" {
		t.Fatalf("udp.mode menu label = %q", labels["udp.mode"])
	}

	args, ok := menuCommand("udp.status", "", "", "")
	if !ok || strings.Join(args, " ") != "udp status" {
		t.Fatalf("udp.status mapping = %v, %v", args, ok)
	}
	for _, mode := range contract.UDPModes() {
		args, ok := menuCommand("udp.mode", string(mode), "", "")
		if !ok || strings.Join(args, " ") != "udp mode "+string(mode) {
			t.Fatalf("udp.mode %s mapping = %v, %v", mode, args, ok)
		}
	}
}
