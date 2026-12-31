//go:build unix

package app

import (
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

// V.05, disk full: a file size limit makes every draft write fail part way, as
// a full disk would. The pending text stays and a later retry succeeds.
func TestV005DiskFull(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "package small\n")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	limit := old
	limit.Cur = 4096
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old) }()
	big := "package big\n" + strings.Repeat("// pending\n", 2000)
	a.applyEditText(big)
	flushed := a.flushDrafts()
	title := a.toast.Title
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if flushed || title == "" || a.edit.Text() != big || !a.isDirty("a.go") || diskText(t, dir, "a.go") != "package main\n" {
		t.Fatalf("flushed=%v toast=%q dirty=%v", flushed, title, a.isDirty("a.go"))
	}
	if !a.flushDrafts() {
		t.Fatal("retry failed", a.toast)
	}
}
