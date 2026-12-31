package coverage

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// Ratio is a statement-weighted count.
type Ratio struct {
	Covered int
	Total   int
}

func (r *Ratio) add(statements int, hit bool) {
	r.Total += statements
	if hit {
		r.Covered += statements
	}
}

func (r *Ratio) plus(o Ratio) {
	r.Covered += o.Covered
	r.Total += o.Total
}

// Percent is false when there is no data, which differs from 0%.
func (r Ratio) Percent() (float64, bool) {
	if r.Total == 0 {
		return 0, false
	}
	return 100 * float64(r.Covered) / float64(r.Total), true
}

// File is the coverage of one source file, bound to its content digest.
type File struct {
	Root       string
	Path       string
	ImportPath string
	Digest     Digest
	Total      Ratio
	Blocks     []Block // sorted, not overlapping
	lines      []Line
	missed     []Pos
}

// PackageSummary is the total of one package in one root.
type PackageSummary struct {
	Root       string
	ImportPath string
	Total      Ratio
}

// Unresolved is a profile entry that could not be tied to source. It is left
// out of the totals.
type Unresolved struct {
	Root   string
	Name   string // file name as the profile wrote it
	Reason string
}

// Report is the immutable result of one run.
type Report struct {
	RunID      uint64
	Scope      testexplorer.Scope
	Started    time.Time
	Mode       Mode
	Files      []*File // sorted by root, then path
	Packages   []PackageSummary
	Total      Ratio
	Partial    []string // why the report is incomplete; empty when complete
	Unresolved []Unresolved
}

type fileKey struct{ root, path string }

// File returns the file's coverage, or nil when there is no data for it.
func (r *Report) File(root, path string) *File {
	if r == nil {
		return nil
	}
	i, ok := slices.BinarySearchFunc(r.Files, fileKey{root, path}, compareFile)
	if !ok {
		return nil
	}
	return r.Files[i]
}

func compareFile(f *File, k fileKey) int {
	return cmp.Or(strings.Compare(f.Root, k.root), strings.Compare(f.Path, k.path))
}

type blockKey struct{ sl, sc, el, ec int }

type fileData struct {
	importPath string
	blocks     map[blockKey]Record
}

// Builder merges the profiles of one run. A run has one set of sources, so
// profiles of different runs cannot be mixed in one Builder.
type Builder struct {
	spec     testexplorer.RunSpec
	dirs     []PackageDir
	snapshot Snapshot
	mode     Mode
	files    map[fileKey]*fileData
	partial  []string
	lost     map[Unresolved]bool
}

// NewBuilder takes the run, the packages from ListPackages and the Snapshot
// captured before the run started.
func NewBuilder(spec testexplorer.RunSpec, dirs []PackageDir, snapshot Snapshot) *Builder {
	return &Builder{spec: spec, dirs: dirs, snapshot: snapshot, files: map[fileKey]*fileData{}, lost: map[Unresolved]bool{}}
}

// MarkPartial records why the report cannot be complete, such as a failed test
// or a target that wrote no profile.
func (b *Builder) MarkPartial(reason string) {
	if !slices.Contains(b.partial, reason) {
		b.partial = append(b.partial, reason)
	}
}

// resolve maps a profile file name to a package and path, preferring the
// target's module over the rest of its root.
func (b *Builder) resolve(t testexplorer.Target, name string) (importPath, path, reason string) {
	slash := strings.LastIndexByte(name, '/')
	base := name[slash+1:]
	if slash <= 0 || strings.ContainsAny(base, `\:`) || !strings.HasSuffix(base, ".go") {
		return "", "", "not an import path followed by a Go file name"
	}
	importPath = name[:slash]
	for _, sameModule := range []bool{true, false} {
		for _, d := range b.dirs {
			if d.Root != t.Root || d.ImportPath != importPath || (d.ModuleDir == t.ModuleDir) != sameModule || !slices.Contains(d.Files, base) {
				continue
			}
			found := joinDir(d.Dir, base)
			if path != "" && path != found {
				return "", "", "import path matches more than one directory"
			}
			path = found
		}
		if path != "" {
			return importPath, path, ""
		}
	}
	return "", "", "no package of this run has that file"
}

// Add merges the profile one target wrote. On error nothing is merged.
func (b *Builder) Add(t testexplorer.Target, p *Profile) error {
	if b.mode != "" && (b.mode == ModeSet) != (p.Mode == ModeSet) {
		return fmt.Errorf("cannot combine cover mode %s with %s", p.Mode, b.mode)
	}
	staged := map[fileKey]*fileData{}
	for _, r := range p.Records {
		importPath, path, reason := b.resolve(t, r.File)
		if reason != "" {
			b.lost[Unresolved{t.Root, r.File, reason}] = true
			continue
		}
		key := fileKey{t.Root, path}
		data := staged[key]
		if data == nil {
			data = &fileData{importPath, map[blockKey]Record{}}
			staged[key] = data
		}
		bk := blockKey{r.StartLine, r.StartCol, r.EndLine, r.EndCol}
		old, seen := data.blocks[bk]
		if !seen && b.files[key] != nil {
			old, seen = b.files[key].blocks[bk]
		}
		if seen {
			if old.NumStmt != r.NumStmt {
				return fmt.Errorf("%s:%d: inconsistent statement count for one block; the profiles are from different sources", r.File, r.StartLine)
			}
			switch {
			case p.Mode == ModeSet:
				r.Count = max(r.Count, old.Count)
			case r.Count > math.MaxUint64-old.Count:
				r.Count = math.MaxUint64
			default:
				r.Count += old.Count
			}
		}
		data.blocks[bk] = r
	}
	for key, data := range staged {
		if b.files[key] == nil {
			b.files[key] = data
			continue
		}
		for bk, r := range data.blocks {
			b.files[key].blocks[bk] = r
		}
	}
	b.mode = p.Mode
	return nil
}

// Report reads the source of every profiled file and computes the result. A
// file that changed since the snapshot is left out and marks the report partial.
func (b *Builder) Report(ctx context.Context) (*Report, error) {
	r := &Report{RunID: b.spec.ID, Scope: b.spec.Scope, Started: b.spec.Started, Mode: b.mode, Partial: slices.Clone(b.partial)}
	lost := make([]Unresolved, 0, len(b.lost))
	for u := range b.lost {
		lost = append(lost, u)
	}
	packages := map[PackageSummary]Ratio{}
	for key, data := range b.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := data.importPath + key.path[strings.LastIndexAny(key.path, `/\`):]
		name = strings.ReplaceAll(name, `\`, "/")
		text, err := readSource(key.path)
		if err != nil {
			lost = append(lost, Unresolved{key.root, name, err.Error()})
			continue
		}
		digest := DigestOf(text)
		if want, ok := b.snapshot[key.path]; !ok || want != digest {
			lost = append(lost, Unresolved{key.root, name, "source changed since the run started"})
			continue
		}
		records := make([]Record, 0, len(data.blocks))
		for _, rec := range data.blocks {
			records = append(records, rec)
		}
		slices.SortFunc(records, func(x, y Record) int {
			return cmp.Or(x.StartLine-y.StartLine, x.StartCol-y.StartCol, x.EndLine-y.EndLine, x.EndCol-y.EndCol)
		})
		for i := 1; i < len(records); i++ {
			prev, next := records[i-1], records[i]
			if cmp.Or(next.StartLine-prev.EndLine, next.StartCol-prev.EndCol) < 0 {
				return nil, fmt.Errorf("%s:%d: inconsistent block layout (blocks overlap); the profiles are from different sources", name, next.StartLine)
			}
		}
		f := &File{Root: key.root, Path: key.path, ImportPath: data.importPath, Digest: digest}
		if err := f.apply(newSource(normalize(text)), records); err != nil {
			lost = append(lost, Unresolved{key.root, name, err.Error()})
			continue
		}
		r.Files = append(r.Files, f)
		r.Total.plus(f.Total)
		pk := PackageSummary{Root: key.root, ImportPath: data.importPath}
		sum := packages[pk]
		sum.plus(f.Total)
		packages[pk] = sum
	}
	for pk, sum := range packages {
		pk.Total = sum
		r.Packages = append(r.Packages, pk)
	}
	slices.SortFunc(r.Files, func(x, y *File) int { return compareFile(x, fileKey{y.Root, y.Path}) })
	slices.SortFunc(r.Packages, func(x, y PackageSummary) int {
		return cmp.Or(strings.Compare(x.Root, y.Root), strings.Compare(x.ImportPath, y.ImportPath))
	})
	slices.SortFunc(lost, func(x, y Unresolved) int {
		return cmp.Or(strings.Compare(x.Root, y.Root), strings.Compare(x.Name, y.Name))
	})
	r.Unresolved = lost
	if len(lost) > 0 {
		r.Partial = append(r.Partial, fmt.Sprintf("%d profiled file(s) could not be matched to source", len(lost)))
	}
	return r, nil
}
