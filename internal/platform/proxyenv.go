package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"routelatch/internal/contract"
)

// The system-wide proxy environment (D49) reaches new processes only. An
// already-running process keeps the environment it was started with; RouteLatch
// cannot change it, and changing these files is not interception. The two file
// layers cover systemd user units (environment.d plus the live user-manager
// environment) and new login/interactive shells (env.sh sourced from a guarded
// marker block in the user's existing rc files).
const (
	// ProxyEnvFileMarker is the first line of every whole file RouteLatch owns.
	// A file whose first line differs is foreign and is never overwritten.
	ProxyEnvFileMarker = "# RouteLatch proxy environment (managed file; do not edit)"
	// ProxyEnvEnvironmentFile is the systemd environment.d drop-in name.
	ProxyEnvEnvironmentFile = "90-routelatch-proxy.conf"
	// ProxyEnvShellFile is the shell fragment name under the config base.
	ProxyEnvShellFile = "env.sh"
	// ProxyEnvRestoreFile records the user-manager values that already existed
	// before RouteLatch set its own, plus the values this instance set so revert
	// can leave a hand-changed key alone. It lives in the instance state
	// directory, is created 0600, and can hold a proxy URL with credentials, so
	// it is never written to state.json, the log or status output.
	ProxyEnvRestoreFile = "proxy-env-restore.json"

	proxyEnvBlockStart = "# >>> RouteLatch proxy environment >>>"
	proxyEnvBlockEnd   = "# <<< RouteLatch proxy environment <<<"

	// ProxyEnvScopeEnvironmentD is the systemd user environment drop-in.
	ProxyEnvScopeEnvironmentD = "environment.d"
	// ProxyEnvScopeShellEnv is the sourced shell fragment.
	ProxyEnvScopeShellEnv = "shell-env"
	// ProxyEnvScopeShellRC is one user rc file carrying the guarded block.
	ProxyEnvScopeShellRC = "shell-rc"
	// User tool integrations added by D62. The two Git entries are the managed
	// include target and the guarded include block in the user's global file.
	ProxyEnvScopeGitConfig  = "git-config"
	ProxyEnvScopeGitInclude = "git-include"
	ProxyEnvScopeNpm        = "npm"
	ProxyEnvScopePip        = "pip"
)

// ErrProxyEnvUnavailable means HOME is not set, so no user environment path can
// be resolved. It is a notice, never a routing failure.
var ErrProxyEnvUnavailable = errors.New("HOME is not set; the system-wide proxy environment is unavailable")

// ProxyEnvConflict means a path RouteLatch would manage exists without its
// ownership marker. The manager refuses to touch it.
type ProxyEnvConflict struct{ Path string }

func (e *ProxyEnvConflict) Error() string {
	return "path exists without RouteLatch ownership markers: " + e.Path
}

// ProxyEnvValues is the exact set of proxy variables written for new processes.
// It is built from BuildProxyEnvironment, so it cannot drift from `env`/`exec`.
type ProxyEnvValues struct {
	HTTPProxy  string
	HTTPSProxy string
	ALLProxy   string
	NoProxy    string
}

// ProxyEnvValuesFor reuses the launcher builder. Both listener addresses must be
// literal loopback addresses; NO_PROXY is the fixed local/LAN list plus the
// safe bypass entries carried by targets.NoProxy.
func ProxyEnvValuesFor(targets Targets) (ProxyEnvValues, error) {
	env, err := BuildProxyEnvironment(nil, targets)
	if err != nil {
		return ProxyEnvValues{}, err
	}
	values := map[string]string{}
	for _, entry := range env {
		if i := strings.IndexByte(entry, '='); i > 0 {
			values[entry[:i]] = entry[i+1:]
		}
	}
	out := ProxyEnvValues{
		HTTPProxy: values[EnvHTTPProxy], HTTPSProxy: values[EnvHTTPSProxy],
		ALLProxy: values[EnvALLProxy], NoProxy: values[EnvNoProxy],
	}
	if err := out.validate(); err != nil {
		return ProxyEnvValues{}, err
	}
	return out, nil
}

// ProxyEnvKeys lists the variable names the feature sets, upper then lower
// case, in the same order the files and `systemctl --user` receive them.
func ProxyEnvKeys() []string {
	return []string{
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "all_proxy", "no_proxy",
	}
}

// assignments is the ordered KEY=value set shared by every surface.
func (v ProxyEnvValues) assignments() [][2]string {
	return [][2]string{
		{"HTTP_PROXY", v.HTTPProxy},
		{"HTTPS_PROXY", v.HTTPSProxy},
		{"ALL_PROXY", v.ALLProxy},
		{"NO_PROXY", v.NoProxy},
		{"http_proxy", v.HTTPProxy},
		{"https_proxy", v.HTTPSProxy},
		{"all_proxy", v.ALLProxy},
		{"no_proxy", v.NoProxy},
	}
}

// Environment returns the KEY=value pairs for one `systemctl --user` call. A
// proxy URL never contains a secret: both listeners are loopback addresses.
func (v ProxyEnvValues) Environment() []string {
	pairs := v.assignments()
	out := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		out = append(out, pair[0]+"="+pair[1])
	}
	return out
}

func (v ProxyEnvValues) validate() error {
	for _, pair := range v.assignments() {
		if pair[1] == "" {
			return localFailure(contract.Internal, "platform.proxyenv",
				"refusing to write an empty proxy environment value")
		}
		if strings.ContainsAny(pair[1], "\n\r'\" \t") {
			return localFailure(contract.Internal, "platform.proxyenv",
				"proxy environment values must not contain quotes, spaces or line breaks")
		}
	}
	return nil
}

// ProxyEnvPaths is the resolved set of user files the feature manages.
type ProxyEnvPaths struct {
	EnvironmentD string
	ShellEnv     string
	RCFiles      []string
	GitConfig    string
	GitManaged   string
	NpmRC        string
	PipConfig    string
}

// ProxyEnvFileState is the truthful per-file view. Scope is one of the
// ProxyEnvScope* constants; Present means the path exists; Managed means it
// carries our exact marker; Drifted means it is managed but its content no
// longer matches the values RouteLatch would write now.
type ProxyEnvFileState struct {
	Path    string
	Scope   string
	Present bool
	Managed bool
	Drifted bool
}

// ProxyEnvInspection is the derived applied-ness. Applied is true only while
// both whole files are managed and at least one rc file carries the block.
type ProxyEnvInspection struct {
	Files   []ProxyEnvFileState
	Applied bool
	Keys    []string
}

// ProxyEnvResult reports what one apply or revert did. Notice is sanitized by
// the caller; it names only local files and best-effort systemd failures.
type ProxyEnvResult struct {
	Inspection ProxyEnvInspection
	Changed    bool
	Notice     string
}

// ProxyEnvManager owns the managed files. Every external dependency (home,
// config base, command runner, PATH lookup) is injectable so tests never touch
// the real user environment or the user manager.
type ProxyEnvManager struct {
	Home       string
	ConfigHome string
	// StateDir owns the restore point for the live user-manager environment. It
	// is the service's instance state directory, not a user config path.
	StateDir string
	Runner   CommandRunner
	LookPath LookPathFunc
	// WriteFile is an optional test seam for a write failure after earlier
	// files were already written. Nil uses writeManagedFile.
	WriteFile func(path string, content []byte) error
	// SystemctlTimeout bounds the best-effort user-manager call. Zero uses 3s.
	SystemctlTimeout time.Duration
}

// NewProxyEnvManager builds the production manager from the current process
// environment. A missing HOME yields an unavailable manager, not a failure of
// the service. stateDir is the instance state directory for the restore point.
func NewProxyEnvManager(stateDir string) *ProxyEnvManager {
	return &ProxyEnvManager{
		Home:       os.Getenv("HOME"),
		ConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		StateDir:   stateDir,
		Runner:     ExecRunner{},
		LookPath:   OSLookPath,
	}
}

// Paths resolves the two whole files and the four rc candidates. A custom
// absolute XDG_CONFIG_HOME is honored everywhere; a relative value is ignored
// and falls back to ~/.config, matching the XDG rule and desktopentry.DataBase.
func (m *ProxyEnvManager) Paths() ProxyEnvPaths {
	configHome := m.ConfigHome
	if !filepath.IsAbs(configHome) {
		configHome = filepath.Join(m.Home, ".config")
	}
	return ProxyEnvPaths{
		EnvironmentD: filepath.Join(configHome, "environment.d", ProxyEnvEnvironmentFile),
		ShellEnv:     filepath.Join(configHome, "routelatch", ProxyEnvShellFile),
		RCFiles: []string{
			filepath.Join(m.Home, ".zshrc"),
			filepath.Join(m.Home, ".bashrc"),
			filepath.Join(m.Home, ".bash_profile"),
			filepath.Join(m.Home, ".profile"),
		},
		GitConfig:  filepath.Join(m.Home, ".gitconfig"),
		GitManaged: filepath.Join(configHome, "routelatch", "gitconfig"),
		NpmRC:      filepath.Join(m.Home, ".npmrc"),
		PipConfig:  filepath.Join(configHome, "pip", "pip.conf"),
	}
}

// Inspect reads the managed paths without changing anything. It derives
// applied-ness from the files, so a manual delete or edit shows up here.
func (m *ProxyEnvManager) Inspect(values ProxyEnvValues) (ProxyEnvInspection, error) {
	if m.Home == "" {
		return ProxyEnvInspection{}, ErrProxyEnvUnavailable
	}
	paths := m.Paths()
	expected := proxyEnvRenderedFiles(values, paths)
	out := ProxyEnvInspection{Keys: ProxyEnvKeys()}

	environmentD, err := inspectProxyEnvFile(paths.EnvironmentD, ProxyEnvScopeEnvironmentD, expected.EnvironmentD)
	if err != nil {
		return ProxyEnvInspection{}, err
	}
	shellEnv, err := inspectProxyEnvFile(paths.ShellEnv, ProxyEnvScopeShellEnv, expected.ShellEnv)
	if err != nil {
		return ProxyEnvInspection{}, err
	}
	out.Files = append(out.Files, environmentD, shellEnv)

	rcWithBlock := 0
	for _, path := range paths.RCFiles {
		state, err := inspectProxyEnvRC(path)
		if err != nil {
			return ProxyEnvInspection{}, err
		}
		if state.Managed {
			rcWithBlock++
		}
		out.Files = append(out.Files, state)
	}
	integrations, err := inspectProxyEnvIntegrations(paths, expected)
	if err != nil {
		return ProxyEnvInspection{}, err
	}
	out.Files = append(out.Files, integrations...)
	out.Applied = environmentD.Managed && shellEnv.Managed && rcWithBlock > 0
	return out, nil
}

// inspectProxyEnvIntegrations reads the optional user-tool files. Their
// applied-ness is reported per file and deliberately does not change the base
// Applied flag: an unavailable tool must not make the shell/systemd layer look
// half-written.
func inspectProxyEnvIntegrations(paths ProxyEnvPaths, expected proxyEnvRendered) ([]ProxyEnvFileState, error) {
	gitConfig, err := inspectProxyEnvFile(paths.GitManaged, ProxyEnvScopeGitConfig, expected.GitConfig)
	if err != nil {
		return nil, err
	}
	gitInclude, err := inspectProxyEnvBlock(paths.GitConfig, ProxyEnvScopeGitInclude, expected.GitInclude)
	if err != nil {
		return nil, err
	}
	npm, err := inspectProxyEnvBlock(paths.NpmRC, ProxyEnvScopeNpm, expected.Npm)
	if err != nil {
		return nil, err
	}
	pip, err := inspectPipBlock(paths.PipConfig, ProxyEnvScopePip, expected.Pip)
	if err != nil {
		return nil, err
	}
	return []ProxyEnvFileState{gitConfig, gitInclude, npm, pip}, nil
}

// inspectPipBlock reports a duplicate proxy option outside the guarded block
// as drift. The block itself can still match its expected bytes while such a
// user-added option makes pip reject the whole file.
func inspectPipBlock(path, scope, expected string) (ProxyEnvFileState, error) {
	state, err := inspectProxyEnvBlock(path, scope, expected)
	if err != nil {
		return ProxyEnvFileState{}, err
	}
	if state.Managed {
		content, readErr := os.ReadFile(path)
		if readErr == nil && pipProxyOutsideBlock(string(content)) {
			state.Drifted = true
		}
	}
	return state, nil
}

// proxyEnvRendered is the exact byte content for each whole file. It is kept
// deterministic so drift detection is a byte comparison, not a heuristic.
type proxyEnvRendered struct {
	EnvironmentD string
	ShellEnv     string
	GitConfig    string
	GitInclude   string
	Npm          string
	Pip          string
}

func proxyEnvRenderedFiles(values ProxyEnvValues, paths ProxyEnvPaths) proxyEnvRendered {
	var env strings.Builder
	env.WriteString(ProxyEnvFileMarker + "\n")
	env.WriteString("# systemd reads this drop-in for new user units. Only new processes\n")
	env.WriteString("# read these values; already-running processes keep their environment.\n")
	for _, pair := range values.assignments() {
		env.WriteString(pair[0] + "=" + pair[1] + "\n")
	}

	var shell strings.Builder
	shell.WriteString(ProxyEnvFileMarker + "\n")
	shell.WriteString("# Sourced by new shells from the guarded rc block. Only new processes\n")
	shell.WriteString("# read these values; already-running processes keep their environment.\n")
	for _, pair := range values.assignments() {
		shell.WriteString("export " + pair[0] + "='" + pair[1] + "'\n")
	}

	var git strings.Builder
	git.WriteString(ProxyEnvFileMarker + "\n")
	git.WriteString("# Included by the guarded block in the user's global Git config.\n")
	git.WriteString("[http]\n")
	git.WriteString("\tproxy = " + values.HTTPProxy + "\n")
	git.WriteString("[https]\n")
	git.WriteString("\tproxy = " + values.HTTPProxy + "\n")

	var npm strings.Builder
	npm.WriteString("proxy=" + values.HTTPProxy + "\n")
	npm.WriteString("https-proxy=" + values.HTTPProxy + "\n")
	npm.WriteString("noproxy=" + values.NoProxy + "\n")

	var pip strings.Builder
	pip.WriteString("proxy = " + values.HTTPProxy + "\n")

	return proxyEnvRendered{
		EnvironmentD: env.String(),
		ShellEnv:     shell.String(),
		GitConfig:    git.String(),
		GitInclude: renderGuardedBlock([]string{
			"[include]",
			"\tpath = " + gitConfigQuote(paths.GitManaged),
		}),
		Npm: renderGuardedBlock(strings.Split(strings.TrimSuffix(npm.String(), "\n"), "\n")),
		Pip: renderGuardedBlock(strings.Split(strings.TrimSuffix(pip.String(), "\n"), "\n")),
	}
}

// renderGuardedBlock builds a leading-newline marker block. The leading
// newline makes removal restore the previous bytes exactly, including a file
// that had no trailing newline.
func renderGuardedBlock(body []string) string {
	var b strings.Builder
	b.WriteString("\n" + proxyEnvBlockStart + "\n")
	for _, line := range body {
		b.WriteString(line + "\n")
	}
	b.WriteString(proxyEnvBlockEnd + "\n")
	return b.String()
}

func renderProxyEnvBlock() string {
	return renderGuardedBlock([]string{
		"# Managed by RouteLatch; only new terminals read it.",
		"if [ -r \"${XDG_CONFIG_HOME:-$HOME/.config}/routelatch/env.sh\" ]; then",
		"  . \"${XDG_CONFIG_HOME:-$HOME/.config}/routelatch/env.sh\"",
		"fi",
	})
}

// gitConfigQuote renders one Git config string value. Git accepts a quoted
// value with backslash escapes; the managed path is local and normally needs no
// quoting at all.
func gitConfigQuote(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	escaped = strings.ReplaceAll(escaped, "\r", `\r`)
	escaped = strings.ReplaceAll(escaped, "\t", `\t`)
	return `"` + escaped + `"`
}

func inspectProxyEnvFile(path, scope, expected string) (ProxyEnvFileState, error) {
	state := ProxyEnvFileState{Path: path, Scope: scope}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return ProxyEnvFileState{}, err
	}
	state.Present = true
	state.Managed = isWholeFileManaged(string(content))
	state.Drifted = state.Managed && string(content) != expected
	return state, nil
}

func inspectProxyEnvRC(path string) (ProxyEnvFileState, error) {
	state := ProxyEnvFileState{Path: path, Scope: ProxyEnvScopeShellRC}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return ProxyEnvFileState{}, err
	}
	state.Present = true
	start, end, ok, regionErr := proxyEnvBlockRegion(string(content))
	if regionErr != nil {
		return state, nil
	}
	state.Managed = ok
	if ok {
		state.Drifted = string(content[start:end]) != renderProxyEnvBlock()[1:]
	}
	return state, nil
}

func inspectProxyEnvBlock(path, scope, expected string) (ProxyEnvFileState, error) {
	state := ProxyEnvFileState{Path: path, Scope: scope}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return ProxyEnvFileState{}, err
	}
	state.Present = true
	start, end, ok, regionErr := proxyEnvBlockRegion(string(content))
	if regionErr != nil {
		return state, nil
	}
	state.Managed = ok
	if ok {
		state.Drifted = string(content[start:end]) != expected[1:]
	}
	return state, nil
}

func isWholeFileManaged(content string) bool {
	if content == "" {
		return false
	}
	line := content
	if i := strings.IndexByte(content, '\n'); i >= 0 {
		line = content[:i]
	}
	return line == ProxyEnvFileMarker
}

// Apply writes both whole files and the guarded block in the existing rc files.
// It preflights every path first: a foreign file, a symlinked whole file or a
// malformed marker block aborts before any write. Each file is replaced
// atomically with a same-directory temp file and its mode is preserved. A write
// failure removes or restores everything this call touched, so the files are
// never left half-applied; the live user environment is changed only after the
// files are complete.
func (m *ProxyEnvManager) Apply(ctx context.Context, values ProxyEnvValues) (ProxyEnvResult, error) {
	if m.Home == "" {
		return ProxyEnvResult{}, ErrProxyEnvUnavailable
	}
	if err := values.validate(); err != nil {
		return ProxyEnvResult{}, err
	}
	paths := m.Paths()
	rendered := proxyEnvRenderedFiles(values, paths)

	// Preflight. Nothing is written unless every managed target is either
	// absent or ours. A symlinked whole file is refused because revert removes
	// the whole file: following the link on apply but removing the link on
	// revert would destroy the link and leave the managed content in the target.
	shellContent, shellPresent, err := readWholeFileForApply(paths.ShellEnv)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if shellPresent && !isWholeFileManaged(shellContent) {
		return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.ShellEnv}
	}
	envDContent, envDPresent, err := readWholeFileForApply(paths.EnvironmentD)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if envDPresent && !isWholeFileManaged(envDContent) {
		return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.EnvironmentD}
	}
	rcTargets := make([]string, 0, len(paths.RCFiles))
	rcContents := map[string]string{}
	for _, path := range paths.RCFiles {
		content, present, rerr := readOptional(path)
		if rerr != nil {
			return ProxyEnvResult{}, rerr
		}
		if !present {
			continue
		}
		if _, _, _, regionErr := proxyEnvBlockRegion(content); regionErr != nil {
			return ProxyEnvResult{}, &ProxyEnvConflict{Path: path}
		}
		rcTargets = append(rcTargets, path)
		rcContents[path] = content
	}
	if len(rcTargets) == 0 {
		// Only a missing rc set creates the documented fallback; .zshrc and
		// .bashrc are never created for the user.
		profile := paths.RCFiles[len(paths.RCFiles)-1]
		rcTargets = append(rcTargets, profile)
		rcContents[profile] = ""
	}

	// Optional user-tool integrations. A whole managed file is refused if a
	// foreign file already occupies the RouteLatch-owned path; block-based
	// files only refuse an incomplete RouteLatch marker pair, so an unrelated
	// user config is never overwritten.
	gitConfigContent, gitConfigPresent, err := readWholeFileForApply(paths.GitManaged)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if gitConfigPresent && !isWholeFileManaged(gitConfigContent) {
		return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.GitManaged}
	}
	gitIncludeContent, gitIncludePresent, err := readOptional(paths.GitConfig)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if gitIncludePresent {
		if _, _, _, regionErr := proxyEnvBlockRegion(gitIncludeContent); regionErr != nil {
			return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.GitConfig}
		}
	}
	npmContent, npmPresent, err := readOptional(paths.NpmRC)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if npmPresent {
		if _, _, _, regionErr := proxyEnvBlockRegion(npmContent); regionErr != nil {
			return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.NpmRC}
		}
	}
	pipContent, pipPresent, err := readOptional(paths.PipConfig)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	pipOutsideProxy := false
	if pipPresent {
		if _, _, _, regionErr := proxyEnvBlockRegion(pipContent); regionErr != nil {
			return ProxyEnvResult{}, &ProxyEnvConflict{Path: paths.PipConfig}
		}
		// pip's configparser rejects a duplicate option as well as a duplicate
		// section. Never add a second proxy; an existing user proxy is left
		// alone and named in the notice.
		pipOutsideProxy = pipProxyOutsideBlock(pipContent)
	}

	writer := m.WriteFile
	if writer == nil {
		writer = writeManagedFile
	}
	var writes []proxyEnvWrite
	write := func(path, content string) error {
		previous, present, err := readOptional(path)
		if err != nil {
			return err
		}
		writes = append(writes, proxyEnvWrite{path: path, previous: previous, existed: present})
		return writer(path, []byte(content))
	}
	rollback := func() error {
		var errs []error
		for i := len(writes) - 1; i >= 0; i-- {
			w := writes[i]
			if w.existed {
				if err := writer(w.path, []byte(w.previous)); err != nil {
					errs = append(errs, err)
				}
				continue
			}
			if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}

	changed := false
	if !shellPresent || shellContent != rendered.ShellEnv {
		if err := write(paths.ShellEnv, rendered.ShellEnv); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	if !envDPresent || envDContent != rendered.EnvironmentD {
		if err := write(paths.EnvironmentD, rendered.EnvironmentD); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	for _, path := range rcTargets {
		next, blockChanged := upsertProxyEnvBlock(rcContents[path])
		if !blockChanged {
			continue
		}
		if err := write(path, next); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	if !gitConfigPresent || gitConfigContent != rendered.GitConfig {
		if err := write(paths.GitManaged, rendered.GitConfig); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	if next, blockChanged := upsertGuardedBlock(gitIncludeContent, rendered.GitInclude); blockChanged {
		if err := write(paths.GitConfig, next); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	if next, blockChanged := upsertGuardedBlock(npmContent, rendered.Npm); blockChanged {
		if err := write(paths.NpmRC, next); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}
	integrationNotice := ""
	if pipOutsideProxy {
		// A previous RouteLatch block plus a hand-added proxy would be a
		// duplicate option. Remove our block so pip keeps loading, and leave the
		// user's own proxy untouched.
		if _, _, ok, _ := proxyEnvBlockRegion(pipContent); ok {
			next, removed, _ := removePipBlock(pipContent)
			if removed {
				if err := write(paths.PipConfig, next); err != nil {
					return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
				}
				changed = true
			}
			integrationNotice = "pip config already sets proxy; RouteLatch removed its conflicting block and left the user value unchanged"
		} else {
			integrationNotice = "pip config already sets proxy; RouteLatch left it unchanged"
		}
	} else if next, blockChanged := upsertPipBlock(pipContent, rendered.Pip); blockChanged {
		if err := write(paths.PipConfig, next); err != nil {
			return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
		}
		changed = true
	}

	// Inspect before touching the user manager: a file failure here still rolls
	// back cleanly instead of leaving a recorded apply with no applied files.
	inspection, err := m.Inspect(values)
	if err != nil {
		return ProxyEnvResult{}, m.rollbackFailure(err, rollback)
	}
	notice := m.applyUserEnvironment(ctx, values)
	if integrationNotice != "" {
		if notice == "" {
			notice = integrationNotice
		} else {
			notice += "; " + integrationNotice
		}
	}
	return ProxyEnvResult{Inspection: inspection, Changed: changed, Notice: notice}, nil
}

// proxyEnvWrite is one path this Apply call changed, with the bytes needed to
// undo it.
type proxyEnvWrite struct {
	path     string
	previous string
	existed  bool
}

// rollbackFailure undoes this call's writes and returns one clear failure. A
// rollback error is included, never hidden behind the original failure.
func (m *ProxyEnvManager) rollbackFailure(cause error, rollback func() error) error {
	if rollbackErr := rollback(); rollbackErr != nil {
		return &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "platform.proxyenv",
			Message: "a managed proxy environment write failed and the earlier writes could not be rolled back completely",
			Err:     errors.Join(cause, rollbackErr),
		}
	}
	return cause
}

// readWholeFileForApply reads a whole-file target and refuses a symlink. Rc
// files are deliberately not covered: only our block is edited there, so
// following the link is symmetric between apply and revert.
func readWholeFileForApply(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", false, &ProxyEnvConflict{Path: path}
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	return string(content), true, nil
}

// Revert removes only what RouteLatch owns: the two whole files when they carry
// the marker and the guarded block from each rc file. Everything else is left
// byte-identical. It is idempotent and safe when nothing was applied. The live
// user manager is touched only when a restore point proves this state recorded
// the values it replaced; a bare revert never unsets the user's own variables.
func (m *ProxyEnvManager) Revert(ctx context.Context) (ProxyEnvResult, error) {
	if m.Home == "" {
		return ProxyEnvResult{}, ErrProxyEnvUnavailable
	}
	paths := m.Paths()
	changed := false
	var notices []string

	for _, item := range []struct {
		path  string
		scope string
	}{
		{paths.ShellEnv, ProxyEnvScopeShellEnv},
		{paths.EnvironmentD, ProxyEnvScopeEnvironmentD},
	} {
		content, present, err := readOptional(item.path)
		if err != nil {
			return ProxyEnvResult{}, err
		}
		if !present {
			continue
		}
		if !isWholeFileManaged(content) {
			notices = append(notices, filepath.Base(item.path)+" was left untouched because it is not managed by RouteLatch")
			continue
		}
		if err := os.Remove(item.path); err != nil {
			return ProxyEnvResult{}, err
		}
		changed = true
	}

	for _, path := range paths.RCFiles {
		content, present, err := readOptional(path)
		if err != nil {
			return ProxyEnvResult{}, err
		}
		if !present {
			continue
		}
		next, removed, regionErr := removeProxyEnvBlock(content)
		if regionErr != nil {
			notices = append(notices, filepath.Base(path)+" has incomplete RouteLatch markers and was left untouched")
			continue
		}
		if !removed {
			continue
		}
		if err := writeManagedFile(path, []byte(next)); err != nil {
			return ProxyEnvResult{}, err
		}
		changed = true
	}

	// The managed Git include target is a whole file; the include line, npm
	// block and pip block live in the user's own files and are removed without
	// touching anything else.
	gitConfigContent, gitConfigPresent, err := readOptional(paths.GitManaged)
	if err != nil {
		return ProxyEnvResult{}, err
	}
	if gitConfigPresent {
		if isWholeFileManaged(gitConfigContent) {
			if err := os.Remove(paths.GitManaged); err != nil {
				return ProxyEnvResult{}, err
			}
			changed = true
		} else {
			notices = append(notices, filepath.Base(paths.GitManaged)+" was left untouched because it is not managed by RouteLatch")
		}
	}
	for _, item := range []struct {
		path string
		rm   func(string) (string, bool, error)
	}{
		{paths.GitConfig, removeGuardedBlock},
		{paths.NpmRC, removeGuardedBlock},
		{paths.PipConfig, removePipBlock},
	} {
		content, present, err := readOptional(item.path)
		if err != nil {
			return ProxyEnvResult{}, err
		}
		if !present {
			continue
		}
		next, removed, regionErr := item.rm(content)
		if regionErr != nil {
			notices = append(notices, filepath.Base(item.path)+" has incomplete RouteLatch markers and was left untouched")
			continue
		}
		if !removed {
			continue
		}
		if err := writeManagedFile(item.path, []byte(next)); err != nil {
			return ProxyEnvResult{}, err
		}
		changed = true
	}

	if notice := m.revertUserEnvironment(ctx); notice != "" {
		notices = append(notices, notice)
	}
	inspection, err := m.Inspect(ProxyEnvValues{})
	if err != nil {
		return ProxyEnvResult{Notice: strings.Join(notices, "; "), Changed: changed}, err
	}
	return ProxyEnvResult{Inspection: inspection, Changed: changed, Notice: strings.Join(notices, "; ")}, nil
}

// applyUserEnvironment records the values that already existed in the user
// manager, then sets RouteLatch's values. The restore point is written before
// the set so a later revert can return the user's own values instead of
// blanking them. It also records the values this instance sets, so revert can
// leave a key the user changed by hand alone. A missing user bus or systemctl
// is a notice.
func (m *ProxyEnvManager) applyUserEnvironment(ctx context.Context, values ProxyEnvValues) string {
	path := m.restorePointPath()
	if path == "" {
		return "the systemd user environment was not updated (no state directory is configured); new login shells still read the managed files"
	}
	point, exists, err := m.readRestorePoint()
	if err != nil {
		return "the systemd user environment was not updated (the previous-environment restore point could not be read); new login shells still read the managed files"
	}
	applied := proxyEnvValueMap(values)
	created := false
	if !exists {
		out, err := m.systemctl(ctx, "show-environment")
		if err != nil {
			return "the systemd user environment was not updated (no user manager or systemctl failure); new login shells still read the managed files"
		}
		point = proxyEnvRestorePoint{Previous: parseSystemdEnvironment(out), Applied: applied}
		var writeErr error
		created, writeErr = m.writeRestorePoint(point)
		if writeErr != nil {
			return "the systemd user environment was not updated (the previous-environment restore point could not be saved); new login shells still read the managed files"
		}
	} else if !equalProxyEnvStrings(point.Applied, applied) {
		point.Applied = applied
		if err := m.replaceRestorePoint(point); err != nil {
			return "the systemd user environment was not updated (the previous-environment restore point could not be saved); new login shells still read the managed files"
		}
	}
	if _, err := m.systemctl(ctx, append([]string{"set-environment"}, values.Environment()...)...); err != nil {
		if created {
			_ = m.deleteRestorePoint()
		}
		return "the systemd user environment was not updated (no user manager or systemctl failure); new login shells still read the managed files"
	}
	return ""
}

// revertUserEnvironment restores the recorded previous values and unsets only
// the keys RouteLatch set that had no previous value. A key whose current value
// no longer equals the value this instance set was changed by hand, so it is
// left untouched and named in the notice. With no restore point it does nothing
// at all: a bare revert must never touch the user's environment.
func (m *ProxyEnvManager) revertUserEnvironment(ctx context.Context) string {
	point, exists, err := m.readRestorePoint()
	if err != nil {
		return "the systemd user environment was left unchanged (the previous-environment restore point could not be read)"
	}
	if !exists {
		return ""
	}
	out, err := m.systemctl(ctx, "show-environment")
	if err != nil {
		return "the systemd user environment was left unchanged (the current user-manager environment could not be read); the previous-environment restore point was kept"
	}
	current := parseSystemdEnvironment(out)
	var setArgs []string
	var unset []string
	var kept []string
	for _, key := range ProxyEnvKeys() {
		want, wasSet := point.Applied[key]
		value, present := current[key]
		if wasSet && (!present || value != want) {
			kept = append(kept, key)
			continue
		}
		if previous, ok := point.Previous[key]; ok {
			setArgs = append(setArgs, key+"="+previous)
		} else {
			unset = append(unset, key)
		}
	}
	if len(setArgs) > 0 {
		if _, err := m.systemctl(ctx, append([]string{"set-environment"}, setArgs...)...); err != nil {
			return "the systemd user environment was not restored (no user manager or systemctl failure); the restore point was kept"
		}
	}
	if len(unset) > 0 {
		if _, err := m.systemctl(ctx, append([]string{"unset-environment"}, unset...)...); err != nil {
			return "the systemd user environment was not cleared (no user manager or systemctl failure); the previous-environment restore point was kept"
		}
	}
	if err := m.deleteRestorePoint(); err != nil {
		return "the previous systemd user environment was restored but its restore point could not be removed"
	}
	if len(kept) > 0 {
		return "the systemd user environment was left unchanged for variables changed outside RouteLatch: " + strings.Join(kept, ", ")
	}
	return ""
}

// systemctl runs one user-manager command with the bounded timeout. An absent
// systemctl and a failing call both return an error; callers turn it into a
// notice and never into a routing failure.
func (m *ProxyEnvManager) systemctl(ctx context.Context, args ...string) (string, error) {
	lookPath := m.LookPath
	if lookPath == nil {
		lookPath = OSLookPath
	}
	if _, err := lookPath("systemctl"); err != nil {
		return "", err
	}
	runner := m.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	timeout := m.SystemctlTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return runner.Output(callCtx, "systemctl", append([]string{"--user"}, args...)...)
}

// parseSystemdEnvironment keeps only the eight managed names from
// `show-environment`; unrelated variables are never stored.
func parseSystemdEnvironment(out string) map[string]string {
	wanted := make(map[string]struct{}, len(ProxyEnvKeys()))
	for _, key := range ProxyEnvKeys() {
		wanted[key] = struct{}{}
	}
	previous := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		i := strings.IndexByte(line, '=')
		if i <= 0 {
			continue
		}
		if _, ok := wanted[line[:i]]; ok {
			previous[line[:i]] = line[i+1:]
		}
	}
	return previous
}

// RestorePointKeys lists the recorded previous variable names, sorted, for the
// status notice. Values are deliberately never returned.
func (m *ProxyEnvManager) RestorePointKeys() ([]string, error) {
	point, exists, err := m.readRestorePoint()
	if err != nil || !exists {
		return nil, err
	}
	keys := make([]string, 0, len(point.Previous))
	for key := range point.Previous {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// proxyEnvRestorePoint is the on-disk form. Previous holds the values that
// existed before RouteLatch set its own; Applied holds the values this instance
// last set, so revert can tell a hand-changed key from one it still owns.
type proxyEnvRestorePoint struct {
	Previous map[string]string `json:"previous"`
	Applied  map[string]string `json:"applied,omitempty"`
}

func (m *ProxyEnvManager) restorePointPath() string {
	if m.StateDir == "" {
		return ""
	}
	return filepath.Join(m.StateDir, ProxyEnvRestoreFile)
}

func (m *ProxyEnvManager) readRestorePoint() (proxyEnvRestorePoint, bool, error) {
	path := m.restorePointPath()
	if path == "" {
		return proxyEnvRestorePoint{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return proxyEnvRestorePoint{}, false, nil
	}
	if err != nil {
		return proxyEnvRestorePoint{}, false, err
	}
	var point proxyEnvRestorePoint
	if err := json.Unmarshal(raw, &point); err != nil {
		// A crash during the old in-place write could leave truncated JSON.
		// Treat it as absent so the next apply rewrites it instead of
		// refusing the user-manager layer forever.
		return proxyEnvRestorePoint{}, false, nil
	}
	point.Previous = filterProxyEnvMap(point.Previous)
	point.Applied = filterProxyEnvMap(point.Applied)
	return point, true, nil
}

// writeRestorePoint creates the point for the first apply since the last
// revert. A valid existing point is never replaced; an absent or unparsable one
// is written.
func (m *ProxyEnvManager) writeRestorePoint(point proxyEnvRestorePoint) (bool, error) {
	if _, exists, err := m.readRestorePoint(); err != nil {
		return false, err
	} else if exists {
		return false, nil
	}
	if err := m.replaceRestorePoint(point); err != nil {
		return false, err
	}
	return true, nil
}

// replaceRestorePoint writes the point via a same-directory temp file and
// rename. Callers either create it or refresh the values this instance set; the
// recorded previous values are preserved.
func (m *ProxyEnvManager) replaceRestorePoint(point proxyEnvRestorePoint) error {
	path := m.restorePointPath()
	if path == "" {
		return localFailure(contract.Internal, "platform.proxyenv", "no state directory is configured for the restore point")
	}
	raw, err := json.Marshal(point)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routelatch-proxyenv-restore-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	if dirFile, derr := os.Open(dir); derr == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

func proxyEnvValueMap(values ProxyEnvValues) map[string]string {
	out := make(map[string]string, len(ProxyEnvKeys()))
	for _, pair := range values.assignments() {
		out[pair[0]] = pair[1]
	}
	return out
}

func filterProxyEnvMap(values map[string]string) map[string]string {
	out := map[string]string{}
	wanted := make(map[string]struct{}, len(ProxyEnvKeys()))
	for _, key := range ProxyEnvKeys() {
		wanted[key] = struct{}{}
	}
	for key, value := range values {
		if _, ok := wanted[key]; ok {
			out[key] = value
		}
	}
	return out
}

func equalProxyEnvStrings(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func (m *ProxyEnvManager) deleteRestorePoint() error {
	path := m.restorePointPath()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func readOptional(path string) (string, bool, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(content), true, nil
}

// writeManagedFile replaces one file atomically. An existing symlink is followed
// and its target is replaced, so the link itself is preserved; the target's
// permission bits are kept and a new file is created with 0600.
func writeManagedFile(path string, content []byte) error {
	target := path
	mode := os.FileMode(0o600)
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink != 0:
		resolved, rerr := filepath.EvalSymlinks(path)
		if rerr != nil {
			return rerr
		}
		target = resolved
		if info, serr := os.Stat(target); serr == nil {
			mode = info.Mode().Perm()
		}
	case err == nil:
		mode = info.Mode().Perm()
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routelatch-proxyenv-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	if dirFile, derr := os.Open(dir); derr == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

// proxyEnvBlockRegion returns the byte range of the whole block including its
// leading separator newline. The returned start points at the start-marker line;
// callers that remove or replace the block also take the byte before it, which
// is the newline the block always begins with.
func proxyEnvBlockRegion(content string) (start, end int, ok bool, err error) {
	startIdx, endIdx := -1, -1
	for lineStart := 0; lineStart <= len(content); {
		lineEnd := strings.IndexByte(content[lineStart:], '\n')
		var line string
		next := len(content)
		if lineEnd < 0 {
			line = content[lineStart:]
		} else {
			line = content[lineStart : lineStart+lineEnd]
			next = lineStart + lineEnd + 1
		}
		switch line {
		case proxyEnvBlockStart:
			if startIdx >= 0 || endIdx >= 0 {
				return 0, 0, false, fmt.Errorf("duplicate or misordered RouteLatch markers")
			}
			startIdx = lineStart
		case proxyEnvBlockEnd:
			if startIdx < 0 || endIdx >= 0 {
				return 0, 0, false, fmt.Errorf("unexpected RouteLatch end marker")
			}
			endIdx = next
		}
		if next >= len(content) {
			break
		}
		lineStart = next
	}
	if startIdx >= 0 && endIdx < 0 {
		return 0, 0, false, fmt.Errorf("RouteLatch start marker has no end marker")
	}
	if endIdx >= 0 && startIdx < 0 {
		return 0, 0, false, fmt.Errorf("RouteLatch end marker has no start marker")
	}
	if startIdx < 0 {
		return 0, 0, false, nil
	}
	return startIdx, endIdx, true, nil
}

func blockStartWithSeparator(content string, start int) int {
	if start > 0 && content[start-1] == '\n' {
		return start - 1
	}
	return start
}

// upsertProxyEnvBlock returns the new content and whether it differs. It never
// appends a second block: an existing block is replaced in place.
func upsertProxyEnvBlock(content string) (string, bool) {
	return upsertGuardedBlock(content, renderProxyEnvBlock())
}

// upsertGuardedBlock is the shared append-or-replace operation for every
// marker block. The block always starts with a newline so removal can restore a
// file that had no trailing newline.
func upsertGuardedBlock(content, block string) (string, bool) {
	start, end, ok, err := proxyEnvBlockRegion(content)
	if err != nil {
		return content, false
	}
	if !ok {
		next := content + block
		return next, next != content
	}
	regionStart := blockStartWithSeparator(content, start)
	next := content[:regionStart] + block + content[end:]
	return next, next != content
}

func removeGuardedBlock(content string) (string, bool, error) {
	start, end, ok, err := proxyEnvBlockRegion(content)
	if err != nil {
		return content, false, err
	}
	if !ok {
		return content, false, nil
	}
	regionStart := blockStartWithSeparator(content, start)
	return content[:regionStart] + content[end:], true, nil
}

func removeProxyEnvBlock(content string) (string, bool, error) {
	return removeGuardedBlock(content)
}

// upsertPipBlock keeps the RouteLatch keys inside the existing [global]
// section. pip rejects duplicate sections, so appending a second [global] would
// break the user's whole pip configuration.
func upsertPipBlock(content, block string) (string, bool) {
	cleaned, _, err := removeGuardedBlock(content)
	if err != nil {
		return content, false
	}
	next := insertPipBlock(cleaned, block)
	return next, next != content
}

func insertPipBlock(content, block string) string {
	_, end, ok := pipGlobalSection(content)
	if !ok {
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		return content + "[global]\n" + block
	}
	if end > 0 && content[end-1] != '\n' {
		return content[:end] + "\n" + block + content[end:]
	}
	return content[:end] + block + content[end:]
}

func removePipBlock(content string) (string, bool, error) {
	return removeGuardedBlock(content)
}

// pipProxyOutsideBlock reports a proxy option in the [global] section that is
// not inside RouteLatch's guarded block. pip rejects duplicate options, so the
// caller must not add another one.
func pipProxyOutsideBlock(content string) bool {
	regionStart, regionEnd := -1, -1
	if start, end, ok, _ := proxyEnvBlockRegion(content); ok {
		regionStart = blockStartWithSeparator(content, start)
		regionEnd = end
	}
	section := ""
	pos := 0
	for pos <= len(content) {
		lineEnd := strings.IndexByte(content[pos:], '\n')
		var line string
		next := len(content)
		if lineEnd < 0 {
			line = content[pos:]
		} else {
			line = content[pos : pos+lineEnd]
			next = pos + lineEnd + 1
		}
		insideBlock := regionStart >= 0 && pos >= regionStart && pos < regionEnd
		if !insideBlock {
			trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			switch {
			case strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]"):
				section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			case section == "global" && trimmed != "" &&
				!strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";"):
				if i := strings.IndexAny(trimmed, "=:"); i > 0 {
					if strings.EqualFold(strings.TrimSpace(trimmed[:i]), "proxy") {
						return true
					}
				}
			}
		}
		if next >= len(content) {
			break
		}
		pos = next
	}
	return false
}

// pipGlobalSection returns the byte range of the [global] section body. The
// range ends at the next section header or at EOF.
func pipGlobalSection(content string) (start, end int, ok bool) {
	pos := 0
	headerEnd := -1
	for pos <= len(content) {
		lineEnd := strings.IndexByte(content[pos:], '\n')
		next := len(content)
		line := content[pos:]
		if lineEnd >= 0 {
			line = content[pos : pos+lineEnd]
			next = pos + lineEnd + 1
		}
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if headerEnd >= 0 {
				return headerEnd, pos, true
			}
			if trimmed == "[global]" {
				headerEnd = next
			}
		}
		if next >= len(content) {
			break
		}
		pos = next
	}
	if headerEnd >= 0 {
		return headerEnd, len(content), true
	}
	return 0, 0, false
}
