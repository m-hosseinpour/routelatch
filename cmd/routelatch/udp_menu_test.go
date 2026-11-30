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

func TestUDPMenuInteractivePromptOffersThreeModes(t *testing.T) {
	options := udpModeMenuOptions()
	want := []struct {
		label string
		value string
	}{
		{"Off — no UDP proxy", "off"},
		{"On — block pool limits (on-block)", "on-block"},
		{"On — direct fallback (on-fallback)", "on-fallback"},
	}
	if len(options) != len(want) {
		t.Fatalf("udp mode prompt has %d options, want %d", len(options), len(want))
	}
	for i, w := range want {
		if options[i].Key != w.label || options[i].Value != w.value {
			t.Fatalf("option %d = %q/%q, want %q/%q", i, options[i].Key, options[i].Value, w.label, w.value)
		}
		args, ok := menuCommand("udp.mode", options[i].Value, "", "")
		if !ok || strings.Join(args, " ") != "udp mode "+w.value {
			t.Fatalf("option %d value %q mapping = %v, %v", i, w.value, args, ok)
		}
	}
}
