package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"latex-sandbox-runner/internal/runner"
)

func run() error {
	src := flag.String("input", "", "stable local project directory containing main.tex")
	dst := flag.String("output", "", "new output directory (must not exist)")
	image := flag.String("image", "localhost/latex-sandbox-runner:dev", "trusted prebuilt image")
	flag.Parse()
	if *src == "" || *dst == "" || flag.NArg() != 0 {
		return errors.New("usage: latex-sandbox-runner -input DIR -output NEW_DIR")
	}
	// SIGINT/SIGTERM cancel the job so deferred container cleanup still runs.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	executor := &runner.PodmanExecutor{}
	if err := executor.Preflight(ctx); err != nil {
		return err
	}
	cfg := runner.Config{Input: *src, Output: *dst, Image: *image}
	if err := cfg.Validate(); err != nil {
		return err
	}
	job, err := runner.NewJob(cfg.Input, cfg.Output, cfg.Image)
	if err != nil {
		return err
	}
	r := &runner.Runner{Executor: executor, Jobs: &runner.MemoryJobStore{}, Artifacts: &runner.FSArtifactStore{}}
	err = r.Run(ctx, job)
	if err == nil || errors.Is(err, runner.ErrCompileFailed) {
		fmt.Printf("Artifacts: %s\n", job.Output)
	}
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
