package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/systemproxy"
)

type fakeSystemProxy struct {
	applyCalls  int
	revertCalls int
	statusCalls int
	err         error
	applied     bool
	files       []systemproxy.FileState
}

func (f *fakeSystemProxy) Apply(_ context.Context, proxy string) (systemproxy.Result, error) {
	f.applyCalls++
	if f.err != nil {
		return systemproxy.Result{}, f.err
	}
	f.applied = true
	return systemproxy.Result{Applied: true, Changed: true, Files: f.files}, nil
}

func (f *fakeSystemProxy) Revert(_ context.Context) (systemproxy.Result, error) {
	f.revertCalls++
	if f.err != nil {
		return systemproxy.Result{}, f.err
	}
	f.applied = false
	return systemproxy.Result{Applied: false, Changed: true, Files: f.files}, nil
}

func (f *fakeSystemProxy) Status(_ context.Context, proxy string) (systemproxy.Result, error) {
	f.statusCalls++
	if f.err != nil {
		return systemproxy.Result{}, f.err
	}
	return systemproxy.Result{Applied: f.applied, Files: f.files}, nil
}

func TestEnvSystemProxyApplyStatusRevert(t *testing.T) {
	f := newEnvTestService(t)
	fake := &fakeSystemProxy{files: []systemproxy.FileState{{
		Path: "/etc/apt/apt.conf.d/95-routelatch-proxy.conf", Scope: "system-apt",
		Present: true, Managed: true,
	}}}
	f.svc.systemProxy = fake

	on := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if !on.Applied || !on.System.Installed || !on.System.Applied {
		t.Fatalf("env on = %+v", on)
	}
	if len(on.System.Files) != 1 || on.System.Files[0].Scope != "system-apt" {
		t.Fatalf("system files = %+v", on.System.Files)
	}
	if fake.applyCalls != 1 {
		t.Fatalf("apply calls = %d", fake.applyCalls)
	}

	status := f.env(t, Request{Op: OpEnvStatus})
	if !status.System.Installed || !status.System.Applied {
		t.Fatalf("status system = %+v", status.System)
	}
	if fake.statusCalls == 0 {
		t.Fatal("status did not query the helper")
	}

	off := f.env(t, Request{Op: OpEnvSet, Mode: "off"})
	if off.Applied || off.System.Applied {
		t.Fatalf("env off = %+v", off)
	}
	if fake.revertCalls != 1 {
		t.Fatalf("revert calls = %d", fake.revertCalls)
	}
}

func TestEnvSystemProxyUnavailableIsANotice(t *testing.T) {
	f := newEnvTestService(t)
	fake := &fakeSystemProxy{err: systemproxy.ErrUnavailable}
	f.svc.systemProxy = fake

	on := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if !on.Applied {
		t.Fatalf("user-level files were not applied: %+v", on)
	}
	if !strings.Contains(on.Notice, "not installed or not running") {
		t.Fatalf("notice = %q", on.Notice)
	}
	if on.System.Installed || on.System.Applied {
		t.Fatalf("system layer = %+v", on.System)
	}
}

func TestEnvOffWarnsWhenTheHelperCannotRemoveRemainingDropIns(t *testing.T) {
	f := newEnvTestService(t)
	f.svc.systemProxy = &fakeSystemProxy{err: systemproxy.ErrUnavailable}
	f.svc.systemProxyFilesPresent = func() bool { return true }
	off := f.env(t, Request{Op: OpEnvSet, Mode: "off"})
	if !strings.Contains(off.Notice, "could not be removed") {
		t.Fatalf("off notice = %q", off.Notice)
	}
	if !strings.Contains(off.System.Notice, "marked drop-ins may remain") {
		t.Fatalf("system notice = %q", off.System.Notice)
	}
}

func TestEnvStatusWarnsAboutStaleDropInsInAnyMode(t *testing.T) {
	f := newEnvTestService(t)
	f.svc.systemProxy = &fakeSystemProxy{err: systemproxy.ErrUnavailable}
	f.svc.systemProxyFilesPresent = func() bool { return true }
	status := f.env(t, Request{Op: OpEnvStatus})
	if !strings.Contains(status.System.Notice, "marked drop-ins may remain") {
		t.Fatalf("system notice = %q", status.System.Notice)
	}
}

func TestEnvOffKeepsARealHelperStatusError(t *testing.T) {
	f := newEnvTestService(t)
	f.svc.systemProxy = &fakeSystemProxy{err: errors.New("boom")}
	f.svc.systemProxyFilesPresent = func() bool { return false }
	off := f.env(t, Request{Op: OpEnvSet, Mode: "off"})
	if !strings.Contains(off.System.Notice, "status could not be read") {
		t.Fatalf("system notice = %q", off.System.Notice)
	}
}

func TestEnvSystemProxyFailureIsANoticeAndStopStillReverts(t *testing.T) {
	f := newEnvTestService(t)
	fake := &fakeSystemProxy{err: errors.New("boom")}
	f.svc.systemProxy = fake

	on := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if !on.Applied || !strings.Contains(on.Notice, "could not be updated") {
		t.Fatalf("env on = %+v", on)
	}
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpMode, Mode: "stopped"}); err != nil {
		t.Fatalf("mode stopped: %v", err)
	}
	if fake.revertCalls != 1 {
		t.Fatalf("stop did not attempt the system revert: %d", fake.revertCalls)
	}
}
