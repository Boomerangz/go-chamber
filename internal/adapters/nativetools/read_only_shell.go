package nativetools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
)

const readOnlySeatbelt = `(version 1)
(deny default)
(allow file-read*)
(allow process-exec process-fork sysctl-read)
(allow file-write-data (literal "/dev/null"))`

func readOnlyCommand(ctx context.Context, command string) (*exec.Cmd, error) {
	const sandbox = "/usr/bin/sandbox-exec"
	if runtime.GOOS != "darwin" {
		return nil, errors.New("read-only shell sandbox is unavailable on this platform")
	}
	if _, err := os.Stat(sandbox); err != nil {
		return nil, errors.New("read-only shell sandbox is unavailable: sandbox-exec not found")
	}
	cmd := exec.CommandContext(ctx, sandbox, "-p", readOnlySeatbelt, "/bin/bash", "-c", command)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	return cmd, nil
}
