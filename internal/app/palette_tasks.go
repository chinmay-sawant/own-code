package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// taskMaxFileBytes caps how much of a Makefile or similar the task scan reads.
const taskMaxFileBytes = 1 << 20

const (
	taskMaxPerSource = 30
	taskFileLimit    = 512 << 10
)

// taskDef is one runnable task. ID is stable (kind:name) and is what the
// palette round-trips; Line is the exact text typed into the shell and is
// rebuilt from validated parts, never from user-typed palette text.
type taskDef struct {
	ID    string
	Label string
	Line  string
	// Dir is the folder a multi-root task runs in; empty otherwise.
	Dir string
}

var (
	taskNameRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,63}$`)
	makeTargetRE = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]*)\s*:($|[^=])`)
)

// detectTasks finds Makefile targets, package.json scripts, go test and
// cargo tasks in root. Only names that pass taskNameRE are offered, so a
// hostile Makefile or package.json cannot smuggle shell syntax into the
// line typed in the terminal.
func detectTasks(root string) []taskDef {
	var out []taskDef

	out = append(out, makeTasks(root)...)
	out = append(out, npmTasks(root)...)

	if fileExists(filepath.Join(root, "go.mod")) {
		out = append(out,
			taskDef{ID: "go:test", Label: "go test ./...", Line: "go test ./..."},
			taskDef{ID: "go:build", Label: "go build ./...", Line: "go build ./..."},
			taskDef{ID: "go:vet", Label: "go vet ./...", Line: "go vet ./..."},
		)
	}

	if fileExists(filepath.Join(root, "Cargo.toml")) {
		out = append(out,
			taskDef{ID: "cargo:build", Label: "cargo build", Line: "cargo build"},
			taskDef{ID: "cargo:test", Label: "cargo test", Line: "cargo test"},
		)
	}

	return out
}

func fileExists(path string) bool {
	info, err := remote.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

// cutTasks is the visible row for targets past a cap. It runs nothing.
func cutTasks(kind, label string) taskDef { return taskDef{ID: kind + ":", Label: label} }

// makeTasks lists plain targets of the first Makefile found. Pattern rules,
// special targets (.PHONY) and variable assignments are skipped.
func makeTasks(root string) []taskDef {
	var file string

	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		if fileExists(filepath.Join(root, name)) {
			file = filepath.Join(root, name)

			break
		}
	}

	if file == "" {
		return nil
	}

	raw, err := remote.ReadFileCapped(file, taskMaxFileBytes)
	if err != nil {
		return []taskDef{cutTasks("make", "Makefile targets not listed: the file could not be read within 1 MB")}
	}
	f := bytes.NewReader(raw)

	var out []taskDef

	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 256<<10)

	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '\t' || line[0] == ' ' || line[0] == '#' {
			continue
		}

		m := makeTargetRE.FindStringSubmatch(line)
		if m == nil || !taskNameRE.MatchString(m[1]) || seen[m[1]] {
			continue
		}

		if len(out) == taskMaxPerSource {
			out = append(out, cutTasks("make", "More Makefile targets not listed (first 30 shown)"))
			break
		}

		seen[m[1]] = true
		out = append(out, taskDef{ID: "make:" + m[1], Label: "make " + m[1], Line: "make " + m[1]})
	}

	return out
}

// npmTasks lists package.json scripts, run with the package manager the
// lockfile implies.
func npmTasks(root string) []taskDef {
	path := filepath.Join(root, "package.json")

	info, err := remote.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > taskFileLimit {
		return nil
	}

	data, err := remote.ReadFile(path)
	if err != nil {
		return nil
	}

	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}

	if json.Unmarshal(data, &pkg) != nil {
		return nil
	}

	runner := "npm run"
	kind := "npm"

	switch {
	case fileExists(filepath.Join(root, "pnpm-lock.yaml")):
		runner, kind = "pnpm run", "pnpm"
	case fileExists(filepath.Join(root, "yarn.lock")):
		runner, kind = "yarn run", "yarn"
	}

	names := make([]string, 0, len(pkg.Scripts))
	for name := range pkg.Scripts {
		if taskNameRE.MatchString(name) {
			names = append(names, name)
		}
	}

	sort.Strings(names)

	cut := len(names) > taskMaxPerSource
	if cut {
		names = names[:taskMaxPerSource]
	}

	out := make([]taskDef, 0, len(names))
	for _, name := range names {
		out = append(out, taskDef{ID: kind + ":" + name, Label: runner + " " + name, Line: runner + " " + name})
	}
	if cut {
		out = append(out, cutTasks(kind, "More package scripts not listed (first 30 shown)"))
	}

	return out
}

// workspaceTasks lists the tasks of the open workspace. In a multi-root
// workspace each readable folder is detected on its own and the task ID is
// "<rootID>/<kind:name>", so the choice stays bound to that folder.
func (a *App) workspaceTasks() []taskDef {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		return nil
	}
	if !a.ws.composite() {
		return detectTasks(a.ws.Root)
	}
	var out []taskDef
	for _, r := range a.ws.Roots() {
		if r.Err != "" {
			continue
		}
		for _, t := range detectTasks(r.Dir) {
			t.ID = string(r.ID) + "/" + t.ID
			t.Label += " — " + r.Name
			t.Dir = r.Dir
			out = append(out, t)
		}
	}
	return out
}

// runTask types one detected task into the integrated terminal, opening it
// when needed. The task is re-resolved by id from a fresh detection. A
// multi-root task always gets a new shell in its own folder: an existing one
// may be elsewhere or busy.
func (a *App) runTask(ctx context.Context, id string) {
	var task *taskDef

	for _, t := range a.workspaceTasks() {
		if t.ID == id {
			t := t
			task = &t

			break
		}
	}

	if task != nil && task.Line == "" {
		a.showToast("info", "Task list cut", task.Label)

		return
	}

	if task == nil {
		a.showToast("info", "Task not found", "That task is no longer defined in this workspace.")

		return
	}

	started := task.Line

	switch {
	case task.Dir != "":
		if !a.startTerminalIn(ctx, a.terminalShell(), task.Dir) {
			return
		}
		started += " in " + task.Dir
	case !a.termOpen || a.term == nil:
		a.toggleTerminal(ctx)
	default:
		a.focusTerminal(ctx)
	}

	a.writeTerminal([]byte(task.Line + "\r"))
	a.showToast("info", "Task started", started)
}
