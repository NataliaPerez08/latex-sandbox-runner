package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// PodmanExecutor runs jobs in ephemeral rootless Podman containers.
type PodmanExecutor struct{}

// Preflight verifies rootless Podman on cgroups v2; call once before Run.
func (e *PodmanExecutor) Preflight(ctx context.Context) error {
	if os.Geteuid() == 0 {
		return errors.New("run as non-root with rootless Podman")
	}
	ctxCheck, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := exec.CommandContext(ctxCheck, "podman", "info", "--format", "{{json .Host}}").Output()
	if err != nil {
		return fmt.Errorf("podman info: %w", err)
	}
	var host struct {
		CgroupVersion string `json:"cgroupVersion"`
		Security      struct {
			Rootless bool `json:"rootless"`
		} `json:"security"`
	}
	if e := json.Unmarshal(info, &host); e != nil {
		return fmt.Errorf("podman info: %w", e)
	}
	if !host.Security.Rootless || host.CgroupVersion != "v2" {
		return fmt.Errorf("rootless Podman with cgroups v2 required (rootless=%v, cgroups=%s)", host.Security.Rootless, host.CgroupVersion)
	}
	return nil
}

// Execute runs the compile container and returns its stdout artifact archive.
func (e *PodmanExecutor) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error) {
	name := "latex-job-" + job.ID
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rootFile := job.RootFile
	if rootFile == "" {
		rootFile = "main.tex"
	}
	args := []string{"run", "--rm", "--name", name, "--pull=never", "--network=none", "--http-proxy=false", "--read-only", "--read-only-tmpfs=false", "--userns=keep-id", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "--cap-drop=ALL", "--security-opt=no-new-privileges", "--cpus=1", "--memory=1g", "--memory-swap=1g", "--pids-limit=128", "--timeout=120", "--ulimit=nofile=256:256", "--tmpfs=/work:rw,nosuid,nodev,noexec,size=512m,mode=1777", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777", "--log-driver=none", "--volume", inputDir + ":/input:ro,Z", "--env", "ROOT_FILE=" + rootFile, job.Image}
	cmd := exec.CommandContext(ctx, "podman", args...)
	cmd.WaitDelay = 5 * time.Second
	stdout := &bounded{max: maxOutput, cancel: cancel}
	stderr := &bounded{max: maxStderr, cancel: cancel}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// Always attempt removal, including when the run was killed by the deadline.
	cleanup := func() {
		c, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		b, e := exec.CommandContext(c, "podman", "rm", "-f", "--ignore", name).CombinedOutput()
		if e != nil {
			fmt.Fprintf(os.Stderr, "cleanup failed for %s: %v %s\n", name, e, b)
		}
	}
	defer cleanup()
	err := cmd.Run()
	if stdout.overflow || stderr.overflow {
		return nil, ErrOutputLimit
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%w: %w", ErrJobInterrupted, ctx.Err())
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() >= 125 {
			return nil, fmt.Errorf("%w: %w: %s", ErrRuntimeFailed, err, stderr.b.String())
		}
		return stdout.b.Bytes(), fmt.Errorf("%w: %w (see compile.log)", ErrCompileFailed, err)
	}
	return stdout.b.Bytes(), nil
}

// bounded buffers up to max bytes; beyond that it cancels the run.
type bounded struct {
	b        bytes.Buffer
	max      int
	overflow bool
	cancel   context.CancelFunc
}

func (w *bounded) Write(p []byte) (int, error) {
	if len(p) > w.max-w.b.Len() {
		w.overflow = true
		w.cancel()
		return 0, ErrOutputLimit
	}
	return w.b.Write(p)
}
