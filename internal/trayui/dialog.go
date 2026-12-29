package trayui

import (
	"context"
	"errors"
)

// InputRequest is one bounded native input dialog request. Title and Prompt are
// fixed labels from this package and never contain caller data.
type InputRequest struct {
	Title      string
	Prompt     string
	AllowEmpty bool
}

// FileRequest is one native file chooser request. StartDir is a local path
// derived from the running instance (not a destination or credential), and the
// optional filter describes the expected file pattern.
type FileRequest struct {
	Title         string
	StartDir      string
	FilterName    string
	FilterPattern string
}

// Dialog is the local native-dialog boundary used for operations that need
// freeform text or a file path. Accepted=false means the user cancelled; err
// is a launch/session failure. The returned value is untrusted caller input:
// it is sent only to the documented validation boundary and is never placed in
// labels, logs, notifications or persisted tray state.
type Dialog interface {
	Input(ctx context.Context, req InputRequest) (string, bool, error)
	File(ctx context.Context, req FileRequest) (string, bool, error)
}

// Administrator is the privileged helper-install boundary. The production
// adapter invokes the current executable through pkexec with a fixed argv and
// --disable-internal-agent, so no terminal or shell is involved and no user
// text is ever passed. A non-empty socks/proxy operand comes from the running
// configuration (validated again by the privileged command).
type Administrator interface {
	TunSetup(ctx context.Context, socks string) error
	TunUninstall(ctx context.Context) error
	EnvSystemSetup(ctx context.Context, proxy string) error
	EnvSystemUninstall(ctx context.Context) error
}

// Errors returned by Trigger/Refresh. They are safe to show as short reasons;
// none contains caller text.
var (
	ErrDialogUnavailable = errors.New("the native dialog could not be started")
	ErrInvalidInput      = errors.New("a non-empty value is required")
	ErrAdminUnavailable  = errors.New("the system authorization helper is unavailable")
	ErrAdminCanceled     = errors.New("the authorization prompt was cancelled")
	ErrAdminFailed       = errors.New("the privileged helper command failed")
)
