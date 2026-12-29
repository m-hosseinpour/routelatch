package trayui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"routelatch/internal/contract"
)

type dialogCall struct {
	useFile bool
	input   InputRequest
	file    FileRequest
}

// canonicalStatePath accepts only a non-empty, absolute state path without NUL
// for the restore picker StartDir. The raw path is never displayed or logged.
func canonicalStatePath(raw string) string {
	if raw == "" || strings.IndexByte(raw, 0) >= 0 || !filepath.IsAbs(raw) {
		return ""
	}
	return raw
}

// dialogFor returns the fixed dialog request for a prompt action. Every label
// in the request is a constant from this package; caller data never enters it.
// statePath is the exact canonical state file used only to derive the restore
// picker's StartDir; display paths stay sanitized elsewhere.
func dialogFor(action Action, target Target, statePath string) (dialogCall, bool) {
	switch action {
	case ActionRuleAdd, ActionBypassAdd:
		title := "Add approved rule"
		if action == ActionBypassAdd {
			title = "Add direct bypass"
		}
		switch target.RuleKind {
		case contract.RuleDomain:
			return dialogCall{input: InputRequest{Title: title, Prompt: "Exact hostname (for example example.com)"}}, true
		case contract.RuleDomainSuffix:
			prompt := "Hostname; its registrable domain and subdomains will be used"
			if target.NarrowSuffix {
				prompt = "Hostname to cover with its subdomains (narrow suffix)"
			}
			return dialogCall{input: InputRequest{Title: title, Prompt: prompt}}, true
		case contract.RuleIP:
			return dialogCall{input: InputRequest{Title: title, Prompt: "IP address (for example 203.0.113.10)"}}, true
		case contract.RuleCIDR:
			return dialogCall{input: InputRequest{Title: title, Prompt: "CIDR range (for example 203.0.113.0/24)"}}, true
		}
		return dialogCall{}, false
	case ActionPoolAdd:
		switch target.InputKind {
		case "file":
			return dialogCall{useFile: true, file: FileRequest{Title: "Add exit from file"}}, true
		case "link":
			return dialogCall{input: InputRequest{Title: "Add exit", Prompt: "Paste the share link"}}, true
		}
		return dialogCall{}, false
	case ActionPoolImport:
		switch target.InputKind {
		case "file":
			return dialogCall{useFile: true, file: FileRequest{Title: "Import exit file"}}, true
		case "v2rayn":
			return dialogCall{useFile: true, file: FileRequest{Title: "Import v2rayN export"}}, true
		case "link":
			return dialogCall{input: InputRequest{Title: "Import source", Prompt: "Paste the share link"}}, true
		case "subscription":
			return dialogCall{input: InputRequest{Title: "Import subscription", Prompt: "Paste the subscription URL"}}, true
		}
		return dialogCall{}, false
	case ActionPoolRepoint:
		return dialogCall{useFile: true, file: FileRequest{Title: "Repoint source to file"}}, true
	case ActionPoolRealDelayTarget:
		return dialogCall{input: InputRequest{Title: "Test real delay with a target", Prompt: "Target host:port, tcp://host:port or tls://host:port"}}, true
	case ActionDiagnose:
		return dialogCall{input: InputRequest{Title: "Diagnose destination", Prompt: "Destination host:port"}}, true
	case ActionRestore:
		start := ""
		if state := canonicalStatePath(statePath); state != "" {
			start = filepath.Join(filepath.Dir(state), "backup")
		}
		return dialogCall{useFile: true, file: FileRequest{
			Title: "Restore state backup", StartDir: start,
			FilterName: "State backups", FilterPattern: "state-*.json",
		}}, true
	case ActionDNSResolver:
		return dialogCall{input: InputRequest{Title: "Set DNS resolver", Prompt: "DoH URL: https://<ip-or-hostname>[:port]/<path>"}}, true
	case ActionDNSResolverServerName:
		return dialogCall{input: InputRequest{Title: "Set resolver server name", Prompt: "DNS hostname (leave empty to clear)", AllowEmpty: true}}, true
	case ActionConfigSetValue:
		req, ok := configValueInput(target.ConfigKey)
		return dialogCall{input: req}, ok
	default:
		return dialogCall{}, false
	}
}

func configValueInput(key string) (InputRequest, bool) {
	switch key {
	case "http_listen":
		return InputRequest{Title: "HTTP listener", Prompt: "Loopback host:port (applies at next engine start)"}, true
	case "socks_listen":
		return InputRequest{Title: "SOCKS listener", Prompt: "Loopback host:port (applies at next engine start)"}, true
	case "diagnostics.queue_limit":
		return InputRequest{Title: "Diagnostic queue limit", Prompt: "Positive integer"}, true
	case "diagnostics.max_concurrent":
		return InputRequest{Title: "Maximum concurrent diagnostics", Prompt: "Positive integer"}, true
	case "diagnostics.retention_days":
		return InputRequest{Title: "Diagnostic retention", Prompt: "Retention in days (positive integer)"}, true
	case "probes.targets":
		return InputRequest{Title: "Probe targets", Prompt: "Comma-separated host:port, tcp:// or tls:// targets (empty clears)", AllowEmpty: true}, true
	case "probes.timeout_ms":
		return InputRequest{Title: "Probe timeout", Prompt: "Timeout in milliseconds (positive integer)"}, true
	case "probes.cooldown_base":
		return InputRequest{Title: "Probe cooldown base", Prompt: "Cooldown in seconds (positive integer)"}, true
	case "probes.cooldown_max":
		return InputRequest{Title: "Probe cooldown maximum", Prompt: "Cooldown in seconds (positive integer)"}, true
	default:
		return InputRequest{}, false
	}
}

// applyDialogValue attaches the transient dialog value to the click target.
// It is sent only to the management request; labels, notifications, logs and
// the cached view/fingerprint never carry it.
func applyDialogValue(action Action, target Target, value string) Target {
	switch action {
	case ActionDNSResolver, ActionDNSResolverServerName:
		target.Input = strings.TrimSpace(value)
	case ActionConfigSetValue:
		target.ConfigValue = value
		target.Input = value
	default:
		target.Input = value
	}
	return target
}

func normalizeDialogError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, ErrDialogUnavailable), errors.Is(err, ErrInvalidInput):
		return err
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return ErrDialogUnavailable
	}
}

func normalizeAdminError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return ctx.Err()
	}
	switch {
	case errors.Is(err, ErrAdminUnavailable):
		return ErrAdminUnavailable
	case errors.Is(err, ErrAdminCanceled), errors.Is(err, context.Canceled):
		return ErrAdminCanceled
	case errors.Is(err, ErrAdminFailed), errors.Is(err, context.DeadlineExceeded):
		return ErrAdminFailed
	default:
		return ErrAdminFailed
	}
}

// jobAdmin executes one privileged helper install/removal through the fixed
// Administrator boundary. The configured listener address is passed only from
// the running configuration to the helper, never to a label or notification.
func (c *Controller) jobAdmin(ctx context.Context, j *job) (string, error) {
	if c.opts.Admin == nil {
		return "", ErrAdminUnavailable
	}
	c.mu.Lock()
	cfg := c.snap.Config
	c.mu.Unlock()
	if (j.action == ActionTunSetup || j.action == ActionEnvSystemSetup) && !cfg.Known {
		// Both privileged installers fix the listener address in a root-owned
		// config; without the running configuration the tray must not silently
		// fall back to a default listener.
		return "", ErrBlocked
	}
	socks, proxy := "", ""
	if cfg.Known {
		socks = cfg.SOCKSListen
		proxy = httpProxyURL(cfg.HTTPListen)
	}
	var err error
	switch j.action {
	case ActionTunSetup:
		err = c.opts.Admin.TunSetup(ctx, socks)
	case ActionTunUninstall:
		err = c.opts.Admin.TunUninstall(ctx)
	case ActionEnvSystemSetup:
		err = c.opts.Admin.EnvSystemSetup(ctx, proxy)
	case ActionEnvSystemUninstall:
		err = c.opts.Admin.EnvSystemUninstall(ctx)
	default:
		return "", ErrBlocked
	}
	if err != nil {
		return "", normalizeAdminError(ctx, err)
	}
	switch j.action {
	case ActionTunSetup:
		return "TUN helper installed", nil
	case ActionTunUninstall:
		return "TUN helper removed", nil
	case ActionEnvSystemSetup:
		return "Package-manager proxy helper installed", nil
	default:
		return "Package-manager proxy helper removed", nil
	}
}

// httpProxyURL is the URL form fixed in the system proxy helper. The running
// configuration stores a loopback host:port, while `env system setup --proxy`
// accepts only a plain http URL, so the tray supplies the scheme itself.
func httpProxyURL(listen string) string {
	listen = strings.TrimSpace(listen)
	if listen == "" {
		return ""
	}
	if strings.HasPrefix(listen, "http://") {
		return listen
	}
	return "http://" + listen
}

func (c *Controller) tunHelperActionBlockedReasonLocked(action Action) string {
	if c.jobBlocksLocked(action) {
		return "another job is running"
	}
	if action == ActionTunSetup && !c.snap.Config.Known {
		return "configuration is unavailable"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "TUN status is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	}
	t := c.snap.Status.Tun
	if !t.Known {
		return "TUN status is unavailable from this engine"
	}
	switch t.State {
	case contract.TunOff, contract.TunStateError, contract.TunUnavailable:
		return ""
	case contract.TunOn:
		return "TUN must be off to change its helper"
	case contract.TunStarting:
		return "TUN is starting"
	case contract.TunStopping:
		return "TUN is stopping"
	default:
		return "the TUN state is unknown"
	}
}

func (c *Controller) envSystemActionBlockedReasonLocked(action Action) string {
	if c.jobBlocksLocked(action) {
		return "another job is running"
	}
	if action == ActionEnvSystemSetup && !c.snap.Config.Known {
		return "configuration is unavailable"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "the engine is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	}
	return ""
}
