package testexplorer

import (
	"strings"
	"time"
)

// PackageError is a failure that no single test accounts for.
type PackageError struct {
	ID      ID
	Message string
	Build   bool
}

// Summary counts leaf tests. A parent is counted only when it failed on its
// own, so a failed subtest and its parent are one failure.
type Summary struct {
	Total, Passed, Failed, Skipped, Canceled, Running int
	// Elapsed adds up package times.
	Elapsed       time.Duration
	PackageErrors []PackageError
}

type resultKey struct {
	module, pkg, name string
}

func keyOf(id ID) resultKey { return resultKey{id.Module, id.Package, id.Name} }

// ancestors calls fn for every proper ancestor of id.
func ancestors(id ID, fn func(resultKey)) {
	for i := 0; i < len(id.Name); i++ {
		if id.Name[i] == '/' {
			fn(resultKey{id.Module, id.Package, id.Name[:i]})
		}
	}
}

// counted returns the test results that stand for themselves: leaves, plus
// parents that failed although no descendant did.
func counted(results []Result) []Result {
	parents, failedBelow := map[resultKey]bool{}, map[resultKey]bool{}
	for _, r := range results {
		ancestors(r.ID, func(k resultKey) {
			parents[k] = true
			if r.Status == StatusFailed {
				failedBelow[k] = true
			}
		})
	}
	var out []Result
	for _, r := range results {
		k := keyOf(r.ID)
		if r.ID.Name != "" && (!parents[k] || (r.Status == StatusFailed && !failedBelow[k])) {
			out = append(out, r)
		}
	}
	return out
}

func failedLeaves(results []Result) []Result {
	var out []Result
	for _, r := range counted(results) {
		if r.Status == StatusFailed {
			out = append(out, r)
		}
	}
	return out
}

func packageFailures(results []Result) []Result {
	failed := map[pkgKey]bool{}
	for _, r := range results {
		if r.ID.Name != "" && r.Status == StatusFailed {
			failed[pkgKey{r.ID.Module, r.ID.Package}] = true
		}
	}
	var out []Result
	for _, r := range results {
		if r.ID.Name == "" && r.Status == StatusFailed && (r.BuildFailed || !failed[pkgKey{r.ID.Module, r.ID.Package}]) {
			out = append(out, r)
		}
	}
	return out
}

// Summarize counts one run's results.
func Summarize(results []Result) Summary {
	var s Summary
	for _, r := range counted(results) {
		s.Total++
		switch r.Status {
		case StatusPassed:
			s.Passed++
		case StatusFailed:
			s.Failed++
		case StatusSkipped:
			s.Skipped++
		case StatusCanceled:
			s.Canceled++
		case StatusRunning:
			s.Running++
		}
	}
	for _, r := range results {
		if r.ID.Name == "" {
			s.Elapsed += r.Elapsed
		}
	}
	for _, r := range packageFailures(results) {
		s.PackageErrors = append(s.PackageErrors, PackageError{ID: r.ID, Message: strings.TrimSpace(r.Output), Build: r.BuildFailed})
	}
	return s
}
