package linux

import "testing"

func TestRedactPathsLongestFirst(t *testing.T) {
	s := RedactPaths(
		"/var/tmp/light-sandbox/job-abc/main.go under /var/tmp/light-sandbox",
		map[string]string{
			"/var/tmp/light-sandbox/job-abc": "<workdir>",
			"/var/tmp/light-sandbox":         "<workroot>",
		},
	)
	want := "<workdir>/main.go under <workroot>"
	if s != want {
		t.Fatalf("got %q want %q", s, want)
	}
}

func TestMapToSandboxPath(t *testing.T) {
	host := "/var/tmp/light-sandbox/job-1"
	mount := "/var/tmp/light-sandbox.ws"
	if got := MapToSandboxPath(host, mount, host); got != mount {
		t.Fatalf("root: %q", got)
	}
	if got := MapToSandboxPath(host, mount, host+"/main"); got != mount+"/main" {
		t.Fatalf("child: %q", got)
	}
	if got := MapToSandboxPath(host, mount, "/usr/bin/python3"); got != "/usr/bin/python3" {
		t.Fatalf("other: %q", got)
	}
}
