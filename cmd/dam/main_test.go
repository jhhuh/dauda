package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLaunchArgs(t *testing.T) {
	for _, tt := range []struct {
		args    []string
		project string
		want    []string
	}{
		{nil, ".", nil},
		{[]string{"--private", "--version"}, ".", []string{"--version"}},
		{[]string{"repo", "exec", "--", "a b"}, "repo", []string{"exec", "--", "a b"}},
		{[]string{"--", "--resume", "a b"}, ".", []string{"--resume", "a b"}},
		{[]string{"--private", "dir space", "--", "--", "", "x; y", "$z"}, "dir space", []string{"--", "", "x; y", "$z"}},
		{[]string{"--gh-token", "dir", "--flag", "foo"}, "dir", []string{"--flag", "foo"}},
	} {
		o, err := parseLaunch("claude", tt.args)
		if err != nil || o.project != tt.project || !reflect.DeepEqual(o.args, tt.want) {
			t.Errorf("parse %q => %#v, %v", tt.args, o, err)
		}
	}
	for _, args := range []string{"--bad", "--new --enter", "--stop --enter", "--no-network --nix", "--no-network --display", "--no-network --ssh-agent", "--host-state --private", "--profile ../escape", "--profile ..", "--server"} {
		if _, err := parseLaunch("claude", strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestStandalone(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"opencode", "opencode --standalone"},
		{"opencode2 -c", "opencode2 --standalone -c"},
		{"opencode2 run prompt", "opencode2 run --standalone prompt"},
		{"opencode2 reload", "opencode2 reload --standalone"},
		{"opencode2 ./project", "opencode2 --standalone ./project"},
		{"opencode2 --server http://localhost", "opencode2 --server http://localhost"},
		{"opencode2 --standalone", "opencode2 --standalone"},
		{"opencode2 serve", "opencode2 serve"},
		{"opencode2 --version", "opencode2 --version"},
	} {
		if got := strings.Join(standalone(strings.Fields(tc.raw)), " "); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestCodexServer(t *testing.T) {
	for _, mode := range []string{"--stdio", "--server"} {
		o, err := parseLaunch("codex", []string{mode})
		if err != nil || !o.fresh || o.args[0] != "app-server" || o.args[1] != "--listen" {
			t.Fatalf("%s: %#v %v", mode, o, err)
		}
	}
	for _, args := range []string{"--server --stdio", "--server --shell", "--stdio --tmux", "--stdio . -- --listen ws://localhost:80"} {
		if _, err := parseLaunch("codex", strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestProjectBoundary(t *testing.T) {
	root := t.TempDir()
	p := paths{home: filepath.Join(root, "home"), state: filepath.Join(root, "state")}
	dir := filepath.Join(p.home, "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := p.canonical(alias); err != nil || got != dir {
		t.Fatalf("%q, %v", got, err)
	}
	for _, d := range []string{"/", "/tmp", "/proc", "/nix/store", p.home, root, "", filepath.Join(root, "missing")} {
		if _, err := p.canonical(d); err == nil {
			t.Errorf("accepted %q", d)
		}
	}
}

func TestNoImplicitHostVars(t *testing.T) {
	t.Setenv("GH_TOKEN", "dummy")
	t.Setenv("GITHUB_TOKEN", "dummy2")
	t.Setenv("SECRET", "never")
	t.Setenv("SSH_AUTH_SOCK", "unavailable")
	p := paths{home: t.TempDir()}
	s := sandbox{env: map[string]string{}}
	if err := p.grants(&s, options{}); err != nil {
		t.Fatal(err)
	}
	if len(s.env) != 0 || len(s.flags) != 0 {
		t.Fatal("host grants leaked")
	}
	var withGitHub options
	withGitHub.gh = true
	if err := p.grants(&s, withGitHub); err != nil {
		t.Fatal(err)
	}
	if s.env["GH_TOKEN"] != "dummy" || s.env["GITHUB_TOKEN"] != "dummy2" || len(s.env) != 2 {
		t.Fatal("wrong grants")
	}
	for _, key := range []string{"HOME", "PATH", "LD_PRELOAD", "BASH_ENV", "NIX_CONFIG", "DAM_PROJECT", "XDG_RUNTIME_DIR", "a-b"} {
		if err := p.grants(&s, options{env: []string{key}}); err == nil {
			t.Errorf("override %s accepted", key)
		}
	}
}

func TestSelection(t *testing.T) {
	root := t.TempDir()
	if err := writeJSON(filepath.Join(root, "selection.json"), generations{Current: "build-1", Previous: "build-2"}); err != nil {
		t.Fatal(err)
	}
	got, err := readGenerations(root)
	if err != nil || got.Current != "build-1" || got.Previous != "build-2" {
		t.Fatal(got, err)
	}
	for _, name := range []string{"..", "build-2/..", "build-1/other", "/tmp/invalid"} {
		if err := writeJSON(filepath.Join(root, "selection.json"), generations{Previous: name}); err != nil {
			t.Fatal(err)
		}
		if _, err := readGenerations(root); err == nil {
			t.Errorf("invalid generation %q", name)
		}
	}
}

func TestProfileIsolation(t *testing.T) {
	p := paths{home: t.TempDir(), state: t.TempDir(), profile: "a"}
	o := options{agent: "codex", project: "/example", profile: "a"}
	host := p.projectState(o)
	o.private = true
	a := p.projectState(o)
	o.profile = "b"
	if a == host || p.projectState(o) == a {
		t.Fatal("state paths collide")
	}
	if (namespaces{PID: os.Getpid(), Mount: 1, PIDNS: 1}).alive() {
		t.Fatal("ignored namespace identity")
	}
}

func TestSocketSymlink(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "rpc.sock")
	if err := os.Symlink("/other/socket", path); err != nil {
		t.Fatal(err)
	}
	if socketURL("unix://"+path) != "" {
		t.Fatal("followed host link")
	}
}
