// Package testexplorer discovers, plans and runs tests without depending on the
// UI. Go is the first adapter; the model keeps runner details out of the view.
package testexplorer

import (
	"context"
	"time"
)

// Kind classifies a runnable item.
type Kind string

// Runnable kinds. TestMain is never listed.
const (
	KindTest      Kind = "test"
	KindBenchmark Kind = "benchmark"
	KindFuzz      Kind = "fuzz"
	KindExample   Kind = "example"
	KindSubtest   Kind = "subtest"
)

// Variant separates in-package tests from external (_test package) tests.
type Variant string

// Package variants.
const (
	VariantInternal Variant = "internal"
	VariantExternal Variant = "external"
)

// ID is the identity of a test. Source position and status are not part of it.
type ID struct {
	Root    string // workspace folder
	Module  string // module directory
	Package string // import path
	Variant Variant
	Name    string // full runtime name, such as TestParse/bad+input
}

// Position is a source location. Line and Column are 1-based; 0 means unknown.
type Position struct {
	File   string
	Line   int
	Column int
}

// Test is a discovered or runtime-learned test.
type Test struct {
	ID      ID
	Kind    Kind
	Pos     Position
	Dynamic bool // learned from run events, not from source
}

// Package is one Go package with tests, or one that could not be fully read.
type Package struct {
	Root       string
	ModuleDir  string
	ModulePath string
	ImportPath string
	Dir        string
	Tests      []Test
	Incomplete []string // why the listing may be missing tests
}

// Module is one Go module in a workspace folder.
type Module struct {
	Root     string
	Dir      string
	Path     string
	Packages []Package
	Err      string
	// Work is the go.work file governing Dir, if any. When Work is set and
	// InWork is false, go commands in Dir only work with GOWORK=off.
	Work   string
	InWork bool
}

// Catalog is the result of one discovery pass.
type Catalog struct {
	Generation uint64
	Modules    []Module
	Errors     []string
}

// Status is the last known outcome of a test or package.
type Status string

// Statuses. The zero value means never run.
const (
	StatusNone     Status = ""
	StatusRunning  Status = "running"
	StatusPassed   Status = "passed"
	StatusFailed   Status = "failed"
	StatusSkipped  Status = "skipped"
	StatusCanceled Status = "canceled"
	StatusStale    Status = "stale"
)

// Result is the last outcome of one test. A package level result has an empty
// ID.Name.
type Result struct {
	ID        ID
	Status    Status
	Elapsed   time.Duration
	Output    string
	Truncated bool
	Failures  []Position
	// BuildFailed marks a package result whose test binary did not build.
	BuildFailed bool
	// Paused marks a running parallel test that is waiting to continue.
	Paused bool
}

// Scope is what a run action was asked to cover.
type Scope string

// Run scopes.
const (
	ScopeTest      Scope = "test"
	ScopePackage   Scope = "package"
	ScopeFolder    Scope = "folder"
	ScopeModule    Scope = "module"
	ScopeRoot      Scope = "root"
	ScopeWorkspace Scope = "workspace"
)

// Target is one go test invocation.
type Target struct {
	Root       string
	ModuleDir  string // working directory
	ModulePath string
	Patterns   []string // package arguments, such as ./parser or ./...
	Run        string   // -run pattern; empty runs everything
	Bench      string   // -bench pattern; empty runs no benchmarks
	Fuzz       string   // -fuzz pattern; set only to actually fuzz
	FuzzTime   string   // -fuzztime; defaults to 10s when Fuzz is set
	Tests      []ID     // tests that were asked for
	Note       string   // the real scope when exact targeting is not possible
	// CoverProfile is the profile path to write. Empty means a normal run,
	// which never depends on coverage being available.
	CoverProfile string
	// NoWorkspace runs with GOWORK=off: a go.work above the module does not
	// list it, so go would refuse to build it.
	NoWorkspace bool
}

// RunSpec is the immutable description of one run. Consumers such as coverage
// identify artifacts by ID and must not change Targets.
type RunSpec struct {
	ID             uint64
	Scope          Scope
	Targets        []Target
	Tags           string // go build tags
	Env            []string
	SourceRevision string // digest of the sources the run was started from
	Started        time.Time
	// Prepare, if set, runs on the run's goroutine before the first target
	// starts. It may set CoverProfile on the targets.
	Prepare func(ctx context.Context, runID uint64, targets []Target)
}
