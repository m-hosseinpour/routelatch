package tun

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"routelatch/internal/contract"
)

// leaseRecord is the only persisted service state. It records the user's last
// explicit wish so a service restart in the same boot can rebuild coverage. A
// fresh boot clears /run, so nothing auto-enables before login; the engine's
// persisted config (R16-D) decides that. It carries no destination, domain or
// flow data (D21).
//
// The UDP fields keep the last applied mode, the applied route and the total
// switch count across a service restart in the same boot (docs/contracts.md
// §11.2). udp_mismatch is set only when a rollback failed, so a restarted
// service does not hide a live/config disagreement.
type leaseRecord struct {
	Desired     string       `json:"desired"` // "on" | "off"
	BootID      string       `json:"boot_id"`
	PID         int          `json:"pid"`
	Interface   string       `json:"interface"`
	Since       string       `json:"since"`
	UDPMode     string       `json:"udp_mode,omitempty"`
	UDPRoute    string       `json:"udp_route,omitempty"`
	UDPLast     leaseUDPLast `json:"udp_last"`
	UDPMismatch bool         `json:"udp_mismatch,omitempty"`
	// UDPEngineDown is the bounded engine-down ring. It lets the first status
	// after an engine or service restart keep the recent direct/blocked window
	// without persisting any destination or flow (docs/contracts.md §11.2,
	// §11.4 state/restart, D21).
	UDPEngineDown []leaseEngineDown `json:"udp_engine_down,omitempty"`
}

type leaseUDPLast struct {
	Route    string `json:"route,omitempty"`
	Since    string `json:"since,omitempty"`
	Switches uint64 `json:"switches"`
}

type leaseEngineDown struct {
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
	Route string `json:"route"`
	Count uint64 `json:"count"`
}

const (
	// engineDownRingLimit and engineDownRingTTL bound the lease ring: the
	// recent window survives a restart, older episodes are discarded.
	engineDownRingLimit = 64
	engineDownRingTTL   = 24 * time.Hour
)

func readBootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Service) readLease() (leaseRecord, bool) {
	b, err := os.ReadFile(s.leasePath)
	if err != nil {
		return leaseRecord{}, false
	}
	var rec leaseRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return leaseRecord{}, false
	}
	if rec.Desired != "on" && rec.Desired != "off" {
		return leaseRecord{}, false
	}
	return rec, true
}

// loadLeaseUDP restores the last applied UDP mode/route and switch count from a
// lease of the same boot. An unknown value falls back to the safe defaults
// rather than becoming direct.
func (s *Service) loadLeaseUDP(rec leaseRecord) {
	mode, ok := contract.ParseUDPMode(rec.UDPMode)
	if !ok {
		mode = contract.DefaultUDPMode
	}
	s.udpMode = mode
	s.udpLast.Switches = rec.UDPLast.Switches
	s.udpLast.Route = contract.TunUDPRoute(rec.UDPLast.Route)
	if !validUDPRoute(s.udpLast.Route) {
		s.udpLast.Route = contract.TunUDPRouteForMode(mode)
	}
	if t, err := time.Parse(time.RFC3339Nano, rec.UDPLast.Since); err == nil {
		s.udpLast.Since = t
	}
	s.engineDown = pruneEngineDown(parseEngineDownRing(rec.UDPEngineDown), s.now(), engineDownRingTTL)
	s.udpDead = lastEngineDownActive(s.engineDown)
	if s.udpDead && mode == contract.UDPModeOff {
		// off never probes or dead-switches; the next enable installs the
		// direct route and the probe loop is idle. An open window from the
		// previous mode ends here instead of staying active forever.
		s.closeEngineDownLocked(s.now())
		s.udpDead = false
	}
	route := contract.TunUDPRoute(rec.UDPRoute)
	if !validUDPRoute(route) {
		route = contract.TunUDPRouteForMode(mode)
	}
	s.udpRoute = route
	s.udpState = contract.TunUDPStateApplied
	if rec.UDPMismatch {
		s.udpState = contract.TunUDPStateMismatch
	}
}

func validUDPRoute(route contract.TunUDPRoute) bool {
	switch route {
	case contract.TunUDPRouteDirect, contract.TunUDPRouteProxied, contract.TunUDPRouteBlocked, contract.TunUDPRouteUnknown:
		return true
	default:
		return false
	}
}

// parseEngineDownRing decodes the lease ring, dropping entries whose route or
// timestamps are not usable. Count keeps the cumulative value from the lease;
// a missing count is derived from position so the ring cannot claim fewer
// episodes than it holds.
func parseEngineDownRing(raw []leaseEngineDown) []contract.TunEngineDown {
	out := make([]contract.TunEngineDown, 0, len(raw))
	for i, entry := range raw {
		route := contract.TunUDPRoute(entry.Route)
		if route != contract.TunUDPRouteDirect && route != contract.TunUDPRouteBlocked {
			continue
		}
		since, err := time.Parse(time.RFC3339Nano, entry.Since)
		if err != nil {
			continue
		}
		var until time.Time
		if entry.Until != "" {
			until, err = time.Parse(time.RFC3339Nano, entry.Until)
			if err != nil || until.Before(since) {
				continue
			}
		}
		count := entry.Count
		if count == 0 {
			count = uint64(i + 1)
		}
		out = append(out, contract.TunEngineDown{Since: since, Until: until, Route: route, Count: count})
	}
	return out
}

// pruneEngineDown drops entries older than the TTL and keeps only the newest
// limit. An active window is always kept: its start is what status must show.
// The newest closed entry is also kept even when it is older than the TTL: it
// carries the cumulative episode count, which may reset only on a boot-id
// change or an explicit lease removal, never because a quiet period passed
// (docs/contracts.md §11.2).
func pruneEngineDown(ring []contract.TunEngineDown, now time.Time, ttl time.Duration) []contract.TunEngineDown {
	if len(ring) == 0 {
		return nil
	}
	newest := len(ring) - 1
	out := make([]contract.TunEngineDown, 0, len(ring))
	for i, entry := range ring {
		ref := entry.Until
		if ref.IsZero() {
			ref = entry.Since
		}
		if ttl > 0 && now.Sub(ref) > ttl && !entry.Active() && i != newest {
			continue
		}
		out = append(out, entry)
	}
	if len(out) > engineDownRingLimit {
		out = out[len(out)-engineDownRingLimit:]
	}
	return out
}

// lastEngineDownActive reports whether the newest recorded episode is still
// open. A closed ring means the path recovered and needs no dead route.
func lastEngineDownActive(ring []contract.TunEngineDown) bool {
	if len(ring) == 0 {
		return false
	}
	return ring[len(ring)-1].Active()
}

func encodeEngineDownRing(ring []contract.TunEngineDown) []leaseEngineDown {
	if len(ring) == 0 {
		return nil
	}
	out := make([]leaseEngineDown, 0, len(ring))
	for _, entry := range ring {
		entryLease := leaseEngineDown{
			Since: entry.Since.UTC().Format(time.RFC3339Nano),
			Route: string(entry.Route),
			Count: entry.Count,
		}
		if !entry.Until.IsZero() {
			entryLease.Until = entry.Until.UTC().Format(time.RFC3339Nano)
		}
		out = append(out, entryLease)
	}
	return out
}

// writeLease replaces the lease atomically with owner-only permissions. A
// partial file is never observed by a restarted service.
func (s *Service) writeLease(desired string) error {
	dir := filepath.Dir(s.leasePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create the TUN runtime directory: %w", err)
	}
	rec := leaseRecord{
		Desired:   desired,
		BootID:    s.bootID(),
		PID:       os.Getpid(),
		Interface: InterfaceName,
		Since:     s.now().UTC().Format(time.RFC3339Nano),
		UDPMode:   string(s.udpMode),
		UDPRoute:  string(s.udpRoute),
		UDPLast: leaseUDPLast{
			Route:    string(s.udpLast.Route),
			Switches: s.udpLast.Switches,
		},
		UDPMismatch:   s.udpState == contract.TunUDPStateMismatch,
		UDPEngineDown: encodeEngineDownRing(pruneEngineDown(s.engineDown, s.now(), engineDownRingTTL)),
	}
	if !s.udpLast.Since.IsZero() {
		rec.UDPLast.Since = s.udpLast.Since.UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode the TUN lease: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".lease-*")
	if err != nil {
		return fmt.Errorf("write the TUN lease: %w", err)
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write the TUN lease: %w", err)
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write the TUN lease: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write the TUN lease: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write the TUN lease: %w", err)
	}
	if err := os.Rename(name, s.leasePath); err != nil {
		return fmt.Errorf("publish the TUN lease: %w", err)
	}
	ok = true
	return nil
}
