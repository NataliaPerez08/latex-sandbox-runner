package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"latex-sandbox-runner/internal/api"
	"latex-sandbox-runner/internal/runner"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address (keep local/private)")
	jobsDir := flag.String("jobs", "jobs", "jobs directory (state and artifacts, per tenant)")
	image := flag.String("image", "localhost/latex-sandbox-runner:dev", "trusted prebuilt image")
	tokenFile := flag.String("token-file", "", "file with '<token> <tenant>' lines (required)")
	concurrency := flag.Int("concurrency", 2, "parallel compiles")
	queue := flag.Int("queue", 64, "waiting queue capacity")
	rate := flag.Int("rate", 60, "max submissions per minute (0 = unlimited)")
	quota := flag.Int("quota", 4, "max active jobs per tenant (0 = unlimited)")
	retention := flag.Duration("retention", 24*time.Hour, "delete finished jobs older than this (0 = disabled)")
	cleanupInterval := flag.Duration("cleanup-interval", 5*time.Minute, "interval between retention scans (0 = 5m default when retention enabled)")
	storageBudget := flag.Int64("storage-budget-mib", 10240, "max MiB reserved for job directories (0 = unlimited)")
	gvisorRoot := flag.Bool("gvisor-root", false, "opt-in root-en-VM with gVisor (runsc); fail-closed, requires root and runsc")
	flag.Parse()
	tokens, admins, err := loadTokens(*tokenFile)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	executor := &runner.PodmanExecutor{GVisorRoot: *gvisorRoot}
	if err := executor.Preflight(ctx); err != nil {
		return err
	}
	if *gvisorRoot {
		log.Printf("gVisor root-en-VM mode enabled (runsc enforced; root without gVisor is rejected)")
	}
	if err := os.MkdirAll(*jobsDir, 0700); err != nil {
		return err
	}
	workDir := filepath.Join(*jobsDir, ".work")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return err
	}
	if err := runner.SweepWorkDir(workDir); err != nil {
		return err
	}
	executor.WorkDir = workDir
	store := &runner.FileJobStore{Root: *jobsDir}
	r := &runner.Runner{Executor: executor, Jobs: store, Artifacts: &runner.FSArtifactStore{}, WorkDir: workDir}
	srv := api.NewServer(ctx, api.Config{
		Runner:             r,
		Jobs:               store,
		Tokens:             tokens,
		Image:              *image,
		JobsDir:            *jobsDir,
		Queue:              *queue,
		Concurrency:        *concurrency,
		RatePerMin:         *rate,
		Quota:              *quota,
		Retention:          *retention,
		CleanupInterval:    *cleanupInterval,
		StorageBudget:      *storageBudget << 20,
		MetricsAdminTokens: admins,
	})
	if err := srv.Recover(); err != nil {
		return err
	}
	srv.CollectOrphans()
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	log.Printf("compile API listening on %s (jobs: %s, tenants: %d)", *addr, *jobsDir, len(tokens))
	select {
	case err := <-errCh:
		srv.WaitCleanup()
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := httpSrv.Shutdown(shutdownCtx)
		srv.WaitCleanup()
		return err
	}
}

// loadTokens parses '<token> <tenant>' lines; '#' comments and blank lines
// are skipped. A single-field line maps to tenant "default". The file must
// not be readable by group or other (0600): it is a credential.
func loadTokens(path string) (map[string]string, map[string]struct{}, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, nil, err
	} else if st.Mode().Perm()&0o077 != 0 {
		return nil, nil, fmt.Errorf("%s: token file must be 0600 (got %04o)", path, st.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	tokens := map[string]string{}
	admins := map[string]struct{}{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 1 {
			fields = append(fields, "default")
		}
		if len(fields) != 2 && len(fields) != 3 {
			return nil, nil, fmt.Errorf("%s: invalid token line: %q", path, line)
		}
		tok, tenant := fields[0], fields[1]
		if !validTenant(tenant) {
			return nil, nil, fmt.Errorf("%s: invalid tenant name: %q", path, tenant)
		}
		if _, dup := tokens[tok]; dup {
			return nil, nil, fmt.Errorf("%s: duplicate token", path)
		}
		if len(fields) == 3 {
			switch fields[2] {
			case "admin":
				admins[tok] = struct{}{}
			default:
				return nil, nil, fmt.Errorf("%s: invalid token role: %q", path, fields[2])
			}
		}
		tokens[tok] = tenant
	}
	if len(tokens) == 0 {
		return nil, nil, errors.New("empty token file")
	}
	return tokens, admins, nil
}

// validTenant restricts tenant names used in storage paths.
func validTenant(t string) bool {
	if t == "" || len(t) > 63 {
		return false
	}
	for _, c := range t {
		if c != '-' && !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'z') {
			return false
		}
	}
	return true
}
