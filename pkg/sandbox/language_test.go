package sandbox

import (
	"strings"
	"testing"
)

func TestResolvePython(t *testing.T) {
	req := &RunRequest{Language: "python3", Code: "print(1)"}
	steps, err := ResolveLanguage(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || !strings.Contains(steps[0].Command[0], "python") {
		t.Fatalf("unexpected steps: %+v", steps)
	}
	if len(req.Files) == 0 || req.Files[0].Path != "main.py" {
		t.Fatalf("source file not injected: %+v", req.Files)
	}
}

func TestSafeJoin(t *testing.T) {
	got, err := SafeJoin("/var/tmp/job", "a/b.txt")
	if err != nil || got != "/var/tmp/job/a/b.txt" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if _, err := SafeJoin("/var/tmp/job", "/etc/passwd"); err == nil {
		t.Fatal("expected absolute path error")
	}
	got2, err := SafeJoin("/var/tmp/job", "../../etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	if got2 != "/var/tmp/job/etc/passwd" {
		t.Fatalf("cleaned escape should stay under root, got %q", got2)
	}
}
