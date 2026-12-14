// Package pool owns the import/trust status view, health bookkeeping, ranking
// and exit selection. It never starts, restarts or reconfigures the engine: a
// selection is a value returned to the dial path (docs/contracts.md §6).
package pool

import (
	"sort"
	"time"

	"routelatch/internal/contract"
)

// Pool is an immutable view built from one consistent state snapshot.
type Pool struct {
	records             []contract.Record
	byID                map[contract.ExitID]int
	health              map[contract.ExitID]contract.ExitHealth
	now                 time.Time
	externalUnavailable bool
}

// BuildOption adjusts a view for a condition the persisted state cannot
// express. It never changes stored records.
type BuildOption func(*Pool)

// WithExternalUnavailable makes the view report Xray-native records as
// temporarily unavailable while the separate Xray process is absent. The
// records keep their stored status; only the view derives unsupported with the
// transient external_unavailable reason, so list, counts and status cannot
// claim they are usable or healthy.
func WithExternalUnavailable(unavailable bool) BuildOption {
	return func(p *Pool) { p.externalUnavailable = unavailable }
}

// Build snapshots the records with their effective status. Expired cooldowns
// read as unknown; the persisted state is normalized by SyncStatuses during a
// mutation, not on the dial path.
func Build(state contract.State, now time.Time, options ...BuildOption) *Pool {
	p := &Pool{
		records: make([]contract.Record, len(state.Records)),
		byID:    make(map[contract.ExitID]int, len(state.Records)),
		health:  make(map[contract.ExitID]contract.ExitHealth, len(state.Health)),
		now:     now,
	}
	for _, h := range state.Health {
		p.health[h.Exit] = h
	}
	copy(p.records, state.Records)
	sort.SliceStable(p.records, func(i, j int) bool {
		if p.records[i].Order != p.records[j].Order {
			return p.records[i].Order < p.records[j].Order
		}
		return p.records[i].ID < p.records[j].ID
	})
	for i := range p.records {
		rec := &p.records[i]
		rec.Status, rec.StatusReason = EffectiveStatus(*rec, p.health[contract.ExitID(rec.ID)], now)
		p.byID[contract.ExitID(rec.ID)] = i
	}
	for _, opt := range options {
		opt(p)
	}
	if p.externalUnavailable {
		p.hideExternalUnavailable()
	}
	return p
}

// hideExternalUnavailable applies the view-only transient verdict. Invalid and
// already-unsupported records keep their own stricter reason; SOCKS5 and
// hysteria2 are served by the adapter and sidecar, not the external process.
func (p *Pool) hideExternalUnavailable() {
	for i := range p.records {
		rec := &p.records[i]
		if rec.Status == contract.RecordInvalid || rec.Status == contract.RecordUnsupported {
			continue
		}
		if rec.Protocol == contract.ProtocolSOCKS5 || rec.Protocol.RequiresSidecar() {
			continue
		}
		rec.Status = contract.RecordUnsupported
		rec.StatusReason = contract.ReasonExternalUnavailable
	}
}

// Records returns the stable display order (user order, then id).
func (p *Pool) Records() []contract.Record { return p.records }

// Record returns one record by exit id.
func (p *Pool) Record(exit contract.ExitID) (contract.Record, bool) {
	i, ok := p.byID[exit]
	if !ok {
		return contract.Record{}, false
	}
	return p.records[i], true
}

// Health returns the persisted health entry for an exit.
func (p *Pool) Health(exit contract.ExitID) (contract.ExitHealth, bool) {
	h, ok := p.health[exit]
	return h, ok
}

// Usable reports whether selection may dial the exit. Invalid, unsupported and
// currently-cooling exits are not usable; unknown is usable because a positive
// sample may not exist yet.
func (p *Pool) Usable(exit contract.ExitID) bool {
	rec, ok := p.Record(exit)
	if !ok {
		return false
	}
	return (rec.Status == contract.RecordHealthy || rec.Status == contract.RecordUnknown) && Dialable(rec)
}

// Dialable is defense in depth for records that predate a validation change:
// a skip-verify record without a pin and a hysteria2 gecko record without an
// obfs password are never dialable even if their cached status says unknown.
// It also refuses a protocol v1 cannot dial, so a legacy unknown-scheme record
// never reaches the engine or a probe; the view derives that record as
// unsupported (EffectiveStatus).
func Dialable(rec contract.Record) bool {
	if rec.InsecureTLS && rec.PinnedPeerCertSHA256 == "" && rec.VerifyPeerCertByName == "" {
		return false
	}
	if rec.Protocol == contract.ProtocolHysteria2 &&
		contract.Hysteria2ObfsPasswordMissing(rec.Hysteria2Obfs, rec.Hysteria2ObfsPassword) {
		return false
	}
	if rec.Protocol != "" && !rec.Protocol.Supported() {
		// Covers http and any scheme outside {vless,trojan,vmess,shadowsocks,
		// socks5,hysteria2}. An empty protocol is out of scope here and keeps
		// its previous handling.
		return false
	}
	return rec.Status != contract.RecordInvalid && rec.Status != contract.RecordUnsupported
}

// Counts summarizes the pool for status/CLI output.
type Counts struct {
	Total       int `json:"total"`
	Usable      int `json:"usable"`
	Healthy     int `json:"healthy"`
	Cooling     int `json:"cooling"`
	Unknown     int `json:"unknown"`
	Unsupported int `json:"unsupported"`
	Invalid     int `json:"invalid"`
}

// Counts computes the status counters.
func (p *Pool) Counts() Counts {
	var c Counts
	for _, rec := range p.records {
		c.Total++
		switch rec.Status {
		case contract.RecordHealthy:
			c.Healthy++
			if Dialable(rec) {
				c.Usable++
			}
		case contract.RecordUnknown:
			c.Unknown++
			if Dialable(rec) {
				c.Usable++
			}
		case contract.RecordCooling:
			c.Cooling++
		case contract.RecordUnsupported:
			c.Unsupported++
		case contract.RecordInvalid:
			c.Invalid++
		}
	}
	return c
}

// EffectiveStatus combines import validity with the cached health bucket. A
// destination-level failure never changes the record; only a transport-level
// failure that reaches the exit sets cooling (docs/contracts.md §5.3, §6.2).
//
// A legacy or hand-edited state record can hold any status for a protocol v1
// can never dial. The view derives the importer's verdict there — http becomes
// unsupported/http_exit_not_verified, any other scheme outside the v1 set
// becomes unsupported/protocol_unsupported, and a hysteria2 gecko record with
// no obfs password becomes unsupported/missing_obfs_password — so counts,
// warnings and doctor agree without rewriting state. The derived verdict wins
// over every stored status except invalid, which is a stricter safety state: a
// legacy cooling or healthy value, a stale reason, and an engine_record_rejected
// or sidecar_unavailable reason from before this rule must not hide the record
// from the unsupported count. A supported protocol with usable settings keeps
// every stored status exactly as before.
func EffectiveStatus(rec contract.Record, h contract.ExitHealth, now time.Time) (contract.RecordStatus, string) {
	if rec.Status == contract.RecordInvalid {
		return contract.RecordInvalid, nonEmpty(rec.StatusReason, "invalid")
	}
	if rec.Protocol == contract.ProtocolHysteria2 &&
		contract.Hysteria2ObfsPasswordMissing(rec.Hysteria2Obfs, rec.Hysteria2ObfsPassword) {
		return contract.RecordUnsupported, contract.ReasonMissingObfsPassword
	}
	if rec.Protocol == contract.ProtocolHTTP {
		return contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified
	}
	if rec.Protocol != "" && !rec.Protocol.Supported() {
		return contract.RecordUnsupported, contract.ReasonProtocolUnsupported
	}
	if rec.Status == contract.RecordUnsupported {
		return contract.RecordUnsupported, nonEmpty(rec.StatusReason, "unsupported")
	}
	if h.Exit == contract.ExitID(rec.ID) {
		switch h.Status {
		case contract.HealthCooling:
			if h.CooldownUntil.After(now) {
				return contract.RecordCooling, cooldownReason(h)
			}
			return contract.RecordUnknown, ""
		case contract.HealthHealthy:
			return contract.RecordHealthy, ""
		}
	}
	switch rec.Status {
	case contract.RecordHealthy:
		return contract.RecordHealthy, ""
	case contract.RecordCooling:
		return contract.RecordCooling, nonEmpty(rec.StatusReason, "cooling")
	default:
		return contract.RecordUnknown, ""
	}
}

func cooldownReason(h contract.ExitHealth) string {
	if h.LastFailureKind != "" {
		return "cooling:" + string(h.LastFailureKind)
	}
	return "cooling"
}

func nonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// Rows is the list view used by `pool list`. It contains no credential, source
// origin or share link.
type Row struct {
	ID          contract.RecordID     `json:"id"`
	Status      contract.RecordStatus `json:"status"`
	Reason      string                `json:"status_reason,omitempty"`
	DisplayName string                `json:"display_name,omitempty"`
	Protocol    contract.Protocol     `json:"protocol"`
	Server      string                `json:"server"`
	Port        uint16                `json:"port"`
	Transport   contract.Transport    `json:"transport"`
	Security    contract.Security     `json:"security"`
	Sources     []contract.SourceID   `json:"sources"`
	Health      *contract.ExitHealth  `json:"health,omitempty"`
	InsecureTLS bool                  `json:"insecure_tls,omitempty"`
	Order       int                   `json:"order"`
	// UDPCapability is the passive, destination-free capability display
	// (D69). Pool.List has no engine evidence, so it starts unknown; the
	// control layer fills it from the live engine and leaves unknown when the
	// engine is unavailable.
	UDPCapability contract.UDPCapability `json:"udp_capability"`
}

// List returns stable rows with effective status and cached health.
func (p *Pool) List() []Row {
	rows := make([]Row, 0, len(p.records))
	for _, rec := range p.records {
		row := Row{
			ID: rec.ID, Status: rec.Status, Reason: rec.StatusReason,
			DisplayName: rec.DisplayName, Protocol: rec.Protocol,
			Server: rec.Server, Port: rec.Port, Transport: rec.Transport,
			Security: rec.Security, Sources: append([]contract.SourceID(nil), rec.SourceIDs...),
			InsecureTLS: rec.InsecureTLS, Order: rec.Order,
			UDPCapability: contract.UDPCapabilityUnknown,
		}
		if h, ok := p.health[contract.ExitID(rec.ID)]; ok {
			copy := h
			row.Health = &copy
		}
		rows = append(rows, row)
	}
	return rows
}

// RecordsForSource returns the records one source currently owns.
func (p *Pool) RecordsForSource(id contract.SourceID) []contract.Record {
	var out []contract.Record
	for _, rec := range p.records {
		for _, src := range rec.SourceIDs {
			if src == id {
				out = append(out, rec)
				break
			}
		}
	}
	return out
}
