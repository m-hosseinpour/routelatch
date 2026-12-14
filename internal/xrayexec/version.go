package xrayexec

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
)

// Version runs `<executable> version` with a bounded timeout and returns the
// version token from the first line, for example "1.260327.1". The executable must
// be an absolute path: the caller identifies one binary and this package never
// searches PATH.
func Version(executable string) (string, error) {
	executable = strings.TrimSpace(executable)
	if executable == "" || !filepath.IsAbs(executable) {
		return "", runtimeFailure("the Xray executable must be an absolute path", nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultVersionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, executable, "version").Output()
	if err != nil {
		return "", runtimeFailure("the Xray version command failed", err)
	}
	version, ok := parseVersion(string(out))
	if !ok {
		return "", runtimeFailure("the Xray version output was not recognized", nil)
	}
	return version, nil
}

func parseVersion(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		for i, field := range fields {
			if field != "Xray" || i+1 >= len(fields) {
				continue
			}
			version := strings.TrimPrefix(fields[i+1], "v")
			if version == "" || version[0] < '0' || version[0] > '9' {
				continue
			}
			return version, true
		}
	}
	return "", false
}
