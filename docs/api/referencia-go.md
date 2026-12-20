# Referencia Go (generada)

!!! warning "Archivo generado"
    No editar a mano. Regenerar con `./scripts/gen-api-ref.sh`.

Generado desde `go doc -all` sobre el árbol de trabajo actual.

## Paquete `internal/runner`

```text
package runner // import "latex-sandbox-runner/internal/runner"


VARIABLES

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
    Typed errors: match with errors.Is, wrap with fmt.Errorf("%w").

var Allowed = map[string]bool{"output.pdf": true, "output.log": true, "output.synctex.gz": true, "compile.log": true}
var Aux = []string{
	"output.aux", "output.fls", "output.fdb_latexmk", "output.toc", "output.lof",
	"output.lot", "output.out", "output.bbl", "output.blg", "output.bcf", "output.run.xml",
}
    Aux artifacts carry latexmk's incremental state (fdb_latexmk checksums
    invalidate it when sources change). Fixed names: compile.sh runs latexmk
    with -jobname=output.


FUNCTIONS

func SweepWorkDir(dir string) error
    SweepWorkDir removes staging and output directories left by a previous
    process (crash, kill, restart). It only touches entries inside dir, which
    must belong to this service. A missing dir is not an error.

func ValidID(id string) bool
    ValidID reports whether id is a job ID assigned by NewJob (32 hex chars).

func ValidRootFile(rootFile string) bool
    ValidRootFile reports whether a project-relative root file is safe to hand
    to latexmk -cd: relative, no traversal, and no "-"-prefixed segment (the
    name ends up on a latexmk command line).


TYPES

type ArtifactStore interface {
	Store(ctx context.Context, job *Job, archive []byte) (files map[string][]byte, err error)
}
    ArtifactStore validates an archive and persists the allowed artifacts to the
    job output directory. It returns the stored files.

type Config struct {
	Input  string
	Output string
	Image  string
}
    Config is a job request before validation.

func (c *Config) Validate() error
    Validate normalizes to absolute paths and enforces the destination contract:
    new and outside the input directory.

type Executor interface {
	Execute(ctx context.Context, job *Job, inputDir string) (archive []byte, err error)
}
    Executor runs one prepared job and returns the raw artifact archive.
    A non-nil error wrapping ErrCompileFailed may still carry a valid archive.

type ExecutorFunc func(ctx context.Context, job *Job, inputDir string) ([]byte, error)
    ExecutorFunc adapts a function to Executor.

func (f ExecutorFunc) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error)

type FSArtifactStore struct{}
    FSArtifactStore stores artifacts as files in the job output directory.

func (s *FSArtifactStore) Store(ctx context.Context, job *Job, archive []byte) (map[string][]byte, error)

type FileJobStore struct {
	Root string

	// Has unexported fields.
}
    FileJobStore persists each job as <Root>/<tenant>/<id>/job.json.

func (s *FileJobStore) Get(ctx context.Context, id string) (*Job, error)
    Get locates a job by ID across tenants; IDs are unguessable random hex.

func (s *FileJobStore) List(ctx context.Context) ([]*Job, error)
    List returns all persisted jobs; unreadable entries are skipped.

func (s *FileJobStore) Save(ctx context.Context, job *Job) error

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
    Job is one compile request: a stable local input directory containing
    main.tex and a fresh output directory outside it.

func NewJob(input, output, image string) (*Job, error)
    NewJob assigns a random ID and the queued state.

type JobStore interface {
	Save(ctx context.Context, job *Job) error
	Get(ctx context.Context, id string) (*Job, error)
}
    JobStore records job state transitions.

type MemoryJobStore struct {
	// Has unexported fields.
}
    MemoryJobStore is an in-memory JobStore for single-process use.

func (s *MemoryJobStore) Get(ctx context.Context, id string) (*Job, error)

func (s *MemoryJobStore) Save(ctx context.Context, job *Job) error

type PodmanExecutor struct {
	// WorkDir holds per-job output directories; empty means the system temp dir.
	WorkDir string
}
    PodmanExecutor runs jobs in ephemeral rootless Podman containers.

func (e *PodmanExecutor) Execute(ctx context.Context, job *Job, inputDir string) ([]byte, error)
    Execute runs the compile container and returns its artifact archive from the
    output volume.

func (e *PodmanExecutor) Preflight(ctx context.Context) error
    Preflight verifies rootless Podman on cgroups v2; call once before Run.

type Runner struct {
	Executor  Executor
	Jobs      JobStore
	Artifacts ArtifactStore
	// WorkDir holds staging directories; empty means the system temp dir.
	WorkDir string
}
    Runner orchestrates preparation, execution and artifact storage.

func (r *Runner) Run(ctx context.Context, job *Job) error
    Run stages a bounded copy of the input, executes it and stores artifacts.
    On ErrCompileFailed the artifacts are still stored for diagnosis.

type State string
    State is the lifecycle state of a job. v0.3 adds persisted and cancelled
    states.

const (
	StateQueued    State = "queued"
	StatePreparing State = "preparing"
	StateRunning   State = "running"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateTimedOut  State = "timed_out"
	StateCancelled State = "cancelled"
)
```

## Paquete `internal/api`

```text
package api // import "latex-sandbox-runner/internal/api"

Package api exposes a local, versioned HTTP API for compile jobs. Every bearer
token maps to one tenant; jobs are authorized per operation and stored under
the tenant's directory. Artifacts are untrusted content and are never rendered
inline.

TYPES

type Config struct {
	Runner      *runner.Runner
	Jobs        *runner.FileJobStore
	Tokens      map[string]string // bearer token -> tenant
	Image       string
	JobsDir     string
	Queue       int           // waiting queue capacity
	Concurrency int           // parallel compiles
	RatePerMin  int           // max POST /v1/jobs per minute; 0 = unlimited
	Quota       int           // max active jobs per tenant; 0 = unlimited
	Retention   time.Duration // delete finished jobs older than this; 0 = disabled
	// CleanupInterval controls periodic retention scans; 0 uses a 5m default.
	CleanupInterval time.Duration
	// StorageBudget caps bytes reserved for job directories; 0 = unlimited.
	StorageBudget int64
	// MetricsAdminTokens grants access to /metrics (operational/admin view).
	// Tokens not present here receive 403 on /metrics.
	MetricsAdminTokens map[string]struct{}
}

type Server struct {
	// Has unexported fields.
}

func NewServer(base context.Context, cfg Config) *Server

func (s *Server) Cleanup(now time.Time)
    Cleanup removes terminal jobs whose retention window has expired, together
    with their inputs, artifacts and state. It is safe to call concurrently and
    is idempotent; a failed removal is retried on the next scan.

func (s *Server) CollectOrphans()
    CollectOrphans removes leftover latex-job-* containers from crashed runs.

func (s *Server) Recover() error
    Recover marks jobs left non-terminal by a previous process as failed.
    These jobs are orphans: this process owns execution and it restarted,
    so no runtime is still attached. The transition is terminal and idempotent.

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request)

func (s *Server) WaitCleanup()
    WaitCleanup blocks until the retention loop has stopped. It returns
    immediately when retention is disabled.

```

