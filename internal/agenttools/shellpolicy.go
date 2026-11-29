package agenttools

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ShellVerdict is the autopilot gate's answer for one command.
type ShellVerdict struct {
	Allowed bool
	Reason  string
}

var (
	deleteBinaries = map[string]bool{"rm": true, "rmdir": true, "unlink": true, "shred": true}
	shellBinaries  = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}
	// wrappers pass the real program on in their arguments.
	wrapperBinaries = map[string]bool{"env": true, "command": true, "xargs": true, "nohup": true, "time": true, "timeout": true, "nice": true, "exec": true, "setsid": true, "stdbuf": true}
	// privilegedOrRaw are refused outright: they escalate or write raw devices.
	privilegedOrRaw = map[string]bool{"sudo": true, "su": true, "doas": true, "dd": true, "mkfs": true, "fdisk": true, "parted": true, "mount": true, "umount": true, "eval": true, "source": true, ".": true}
)

// ClassifyShell decides whether autopilot may run command. It parses the shell
// syntax structurally (it never runs anything) and fails closed: anything it
// cannot parse is refused. Autopilot refuses deletion (rm -rf and friends,
// find -delete, git clean/rm), privilege escalation, raw-device tools,
// force-pushes, hard resets, and running script files (./x.sh, sh x.sh, piping
// into a shell, eval/source). Plain build, test, search and inspection
// commands pass; the sandbox then limits what even those can touch.
func ClassifyShell(command string) ShellVerdict {
	if strings.TrimSpace(command) == "" {
		return ShellVerdict{Reason: "empty command"}
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "command")
	if err != nil {
		return ShellVerdict{Reason: fmt.Sprintf("could not parse the command: %v", err)}
	}
	var reason string
	deny := func(r string) {
		if reason == "" {
			reason = r
		}
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		args := make([]string, 0, len(call.Args))
		for _, w := range call.Args {
			args = append(args, wordValue(w))
		}
		classifyCall(args, deny)
		return true
	})
	if reason != "" {
		return ShellVerdict{Reason: reason}
	}
	return ShellVerdict{Allowed: true}
}

func classifyCall(args []string, deny func(string)) {
	for len(args) > 0 {
		prog := filepath.Base(args[0])
		switch {
		case args[0] == "":
			deny("the command name is built dynamically, so it cannot be checked")
			return
		case privilegedOrRaw[prog]:
			deny(prog + " is not allowed in autopilot")
			return
		case deleteBinaries[prog]:
			deny("deleting files (" + prog + ") is not allowed in autopilot")
			return
		case strings.Contains(args[0], "/") && !strings.HasPrefix(args[0], "/usr/") && !strings.HasPrefix(args[0], "/bin/") && !strings.HasPrefix(args[0], "/opt/"):
			deny("running a script or program by path (" + args[0] + ") is not allowed in autopilot")
			return
		case prog == "git":
			if r := classifyGit(args[1:]); r != "" {
				deny(r)
			}
			return
		case prog == "find":
			for i, a := range args[1:] {
				if a == "-delete" {
					deny("find -delete is not allowed in autopilot")
				}
				if (a == "-exec" || a == "-execdir" || a == "-ok") && i+2 < len(args) {
					classifyCall(args[i+2:], deny)
				}
			}
			return
		case prog == "chmod" || prog == "chown" || prog == "chgrp":
			for _, a := range args[1:] {
				if strings.HasPrefix(a, "-") && strings.ContainsAny(a, "R") {
					deny(prog + " -R is not allowed in autopilot")
				}
			}
			return
		case shellBinaries[prog]:
			classifyShellCall(args[1:], deny)
			return
		case wrapperBinaries[prog]:
			// Skip the wrapper and its own flags/assignments; check what it runs.
			i := 1
			for i < len(args) && (strings.HasPrefix(args[i], "-") || strings.Contains(args[i], "=")) {
				i++
			}
			if prog == "timeout" && i < len(args) {
				i++ // the duration
			}
			args = args[min(i, len(args)):]
			continue
		}
		return
	}
}

func classifyShellCall(args []string, deny func(string)) {
	for i, a := range args {
		if a == "-c" && i+1 < len(args) {
			if v := ClassifyShell(args[i+1]); !v.Allowed {
				deny(v.Reason)
			}
			return
		}
	}
	// A shell without -c reads a script file or stdin: both run unseen code.
	deny("running a shell script or piping into a shell is not allowed in autopilot")
}

func classifyGit(args []string) string {
	sub := ""
	rest := args
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			if args[i] == "-C" || args[i] == "-c" {
				i++
			}
			continue
		}
		sub, rest = args[i], args[i+1:]
		break
	}
	has := func(flags ...string) bool {
		for _, a := range rest {
			for _, f := range flags {
				if a == f || strings.HasPrefix(a, f+"=") {
					return true
				}
			}
		}
		return false
	}
	switch sub {
	case "rm":
		return "git rm is not allowed in autopilot"
	case "clean":
		return "git clean is not allowed in autopilot"
	case "reset":
		if has("--hard", "--merge", "--keep") {
			return "git reset --hard is not allowed in autopilot"
		}
	case "push":
		if has("--force", "-f", "--force-with-lease", "--delete", "-d", "--mirror") {
			return "a forced or deleting git push is not allowed in autopilot"
		}
	case "checkout", "restore", "stash":
		if has(".", "--", "drop", "clear") && sub != "stash" || sub == "stash" && has("drop", "clear") {
			return "git " + sub + " can discard work and is not allowed in autopilot"
		}
	case "branch":
		if has("-D", "-d", "--delete") {
			return "deleting branches is not allowed in autopilot"
		}
	}
	return ""
}

func wordValue(w *syntax.Word) string {
	var b bytes.Buffer
	for _, p := range w.Parts {
		switch x := p.(type) {
		case *syntax.Lit:
			b.WriteString(x.Value)
		case *syntax.SglQuoted:
			b.WriteString(x.Value)
		case *syntax.DblQuoted:
			for _, q := range x.Parts {
				if l, ok := q.(*syntax.Lit); ok {
					b.WriteString(l.Value)
				} else {
					return "" // expansion inside quotes: unknowable
				}
			}
		default:
			return "" // parameter/command substitution, globs: unknowable
		}
	}
	return b.String()
}
