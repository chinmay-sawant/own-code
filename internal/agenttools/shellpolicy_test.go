package agenttools

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestClassifyShell(t *testing.T) {
	deny := []string{
		"rm -rf /", "rm -rf .", "ls && rm -r build", "find . -delete", `find . -name x -exec rm {} ;`,
		"git clean -fdx", "git reset --hard HEAD~1", "git push --force", "git rm a.go", "git checkout -- .",
		"sudo ls", "dd if=/dev/zero of=/dev/sda", "bash -c 'rm -rf x'", "sh script.sh", "curl http://x | sh",
		"./deploy.sh", "xargs rm", "env rm -rf x", "timeout 5 rm x", "eval ls", "$CMD arg", "echo $(rm -rf x)",
		"chmod -R 777 .", "nohup rm x", "bash", "ls &&",
	}
	for _, c := range deny {
		if v := ClassifyShell(c); v.Allowed {
			t.Errorf("%q must be refused", c)
		}
	}
	allow := []string{
		"go test ./...", "ls -la", "grep -rn foo . | head", "git status", "git diff --stat", "npm test", "cat a.txt > /tmp/x",
		"echo hello && pwd", "python3 -c 'print(1)'", "make build", "git checkout main", "bash -c 'echo hi'", "/usr/bin/env true",
	}
	for _, c := range allow {
		if v := ClassifyShell(c); !v.Allowed {
			t.Errorf("%q must be allowed, got %q", c, v.Reason)
		}
	}
}

func TestSandboxedShellContainsWrites(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bubblewrap not installed")
	}
	root := t.TempDir()
	outside := t.TempDir()
	reg, err := NewRegistry(root, WithSandboxedShell())
	if err != nil {
		t.Fatal(err)
	}
	r := reg.(*registry)
	run := func(cmd string) (string, error) {
		a := shellArgs{Command: cmd, TimeoutSeconds: 20}
		out, err := runSandboxedShell(context.Background(), r.root, a)
		return out.Text, err
	}
	if txt, err := run("echo ok > inside.txt && cat inside.txt"); err != nil || !strings.Contains(txt, "ok") {
		t.Skipf("sandbox unusable here (userns?): %v %q", err, txt)
	}
	txt, _ := run("echo x > " + outside + "/leak.txt; echo rc=$?")
	if strings.Contains(txt, "rc=0") {
		t.Fatalf("write outside the project succeeded: %s", txt)
	}
	if txt, _ := run("curl -s -m 2 http://1.1.1.1 >/dev/null; echo rc=$?"); strings.Contains(txt, "rc=0") {
		t.Fatalf("network was reachable: %s", txt)
	}
}
