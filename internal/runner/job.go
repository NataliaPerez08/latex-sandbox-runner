package runner

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"strings"
	"time"
)

// ValidRootFile reports whether a project-relative root file is safe to hand
// to latexmk -cd: relative, no traversal, and no "-"-prefixed segment (the
// name ends up on a latexmk command line).
func ValidRootFile(rootFile string) bool {
	if rootFile == "" || strings.Contains(rootFile, "\x00") {
		return false
	}
	if path.IsAbs(rootFile) || strings.Contains(rootFile, "..") {
		return false
	}
	for _, seg := range strings.Split(rootFile, "/") {
		if seg == "" || strings.HasPrefix(seg, "-") {
			return false
		}
	}
	return true
}

// State is the lifecycle state of a job. v0.3 adds persisted and cancelled states.
type State string

const (
	StateQueued    State = "queued"
	StatePreparing State = "preparing"
	StateRunning   State = "running"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateTimedOut  State = "timed_out"
	StateCancelled State = "cancelled"
)

// Job is one compile request: a stable local input directory containing
// main.tex and a fresh output directory outside it.
type Job struct {
	ID             string
	Tenant         string
	Input          string
	Output         string
	Image          string
	RootFile       string
	State          State
	Created        time.Time
	Started        time.Time
	Ended          time.Time
	Error          string
	IdempotencyKey string
}

// NewJob assigns a random ID and the queued state.
func NewJob(input, output, image string) (*Job, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	return &Job{
		ID:      hex.EncodeToString(id[:]),
		Input:   input,
		Output:  output,
		Image:   image,
		State:   StateQueued,
		Created: time.Now(),
	}, nil
}

// Typed errors: match with errors.Is, wrap with fmt.Errorf("%w").
var (
	ErrNoMainTex         = errors.New("main.tex missing or not regular")
	ErrInputTooLarge     = errors.New("input size limit exceeded")
	ErrTooManyEntries    = errors.New("too many input entries")
	ErrNonRegularInput   = errors.New("non-regular input")
	ErrOutputExists      = errors.New("output path must not exist")
	ErrOutputInsideInput = errors.New("output must be outside input")
	ErrOutputLimit       = errors.New("runtime output limit exceeded")
	ErrJobInterrupted    = errors.New("job interrupted")
	ErrRuntimeFailed     = errors.New("runtime failed")
	ErrNoValidArchive    = errors.New("no valid result archive")
	ErrCompileFailed     = errors.New("compilation failed")
	ErrMissingPDF        = errors.New("successful compile missing PDF header")
)
