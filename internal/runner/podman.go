package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// PodmanExecutor runs jobs in ephemeral rootless Podman containers.
type PodmanExecutor struct {
	// WorkDir holds per-job output directories; empty means the system temp dir.
	WorkDir string
}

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

// Execute runs the compile container and returns its artifact archive from the output volume.
func (e *PodmanExecutor) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error) {
	name := "latex-job-" + job.ID
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	outDir, err := os.MkdirTemp(e.WorkDir, "latex-out-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(outDir)
	rootFile := job.RootFile
	if rootFile == "" {
		rootFile = "main.tex"
	}
	args := []string{"run", "--rm", "--name", name, "--pull=never", "--network=none", "--http-proxy=false", "--read-only", "--read-only-tmpfs=false", "--userns=keep-id", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "--cap-drop=ALL", "--security-opt=no-new-privileges", "--cpus=1", "--memory=1g", "--memory-swap=1g", "--pids-limit=128", "--ulimit=nofile=256:256", fmt.Sprintf("--ulimit=fsize=%d:%d", maxOutput, maxOutput), "--tmpfs=/work:rw,nosuid,nodev,noexec,size=512m,mode=1777", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777", "--log-driver=none", "--timeout=120", "--volume", inputDir + ":/input:ro,Z", "--volume", outDir + ":/output:rw,Z", "--env", "ROOT_FILE=" + rootFile, "--env", "RESULT_TAR=/output/result.tar", job.Image}
	cmd := exec.CommandContext(ctx, "podman", args...)
	cmd.WaitDelay = 5 * time.Second
	stderr := &bounded{max: maxStderr, cancel: cancel}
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
	err = cmd.Run()
	if stderr.overflow {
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
		// Compile failed inside the container; the archive still carries
		// compile.log and output.log for the client.
	}
	archive, readErr := readResult(filepath.Join(outDir, "result.tar"))
	if readErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrRuntimeFailed, readErr)
	}
	if err != nil {
		return archive, fmt.Errorf("%w: %w (see compile.log)", ErrCompileFailed, err)
	}
	return archive, nil
}

// readResult opens the container's result without following symlinks and
// without blocking on FIFOs, checks type and size before reading, and bounds
// the read. The file lives in a directory the container can write to.
func readResult(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("result is not a regular file")
	}
	if st.Size() > maxOutput {
		return nil, ErrOutputLimit
	}
	return io.ReadAll(io.LimitReader(f, maxOutput+1))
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
