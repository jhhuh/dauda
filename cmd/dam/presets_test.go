package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func presetFixture(t *testing.T) (paths, string, string) {
	t.Helper()
	base := t.TempDir()
	p := paths{home: filepath.Join(base, "home"), state: filepath.Join(base, "state"), profile: "default"}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	dir := filepath.Join(base, "project")
	for _, sub := range []string{dir, p.presetsDir(), p.home} {
		if err := os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return p, dir, filepath.Join(p.presetsDir(), "work.json")
}

func TestPresetLaunch(t *testing.T) {
	p, project, file := presetFixture(t)
	t.Setenv("SAMPLE", "not-a-real-token")
	if err := writeJSON(file, preset{Schema: 1, Private: true, NoNetwork: true, Grants: []string{"git"}, Env: []string{"SAMPLE"},
		Shares: []share{{Name: "notes", Path: "~/notes"}}}); err != nil {
		t.Fatal(err)
	}
	o, err := parseLaunch("opencode2", []string{"--preset", "work", "--profile", "dev", "--env", "SECOND", project, "--", "run", "test"})
	if err != nil {
		t.Fatal(err)
	}
	base := o
	base.preset, base.private = "", true
	if err := p.applyPreset(&o, "work"); err != nil {
		t.Fatal(err)
	}
	if !o.fresh || !o.private || !o.noNet || !o.git || o.profile != "dev" || o.project != project || strings.Join(o.args, " ") != "run test" ||
		strings.Join(o.env, ",") != "SECOND,SAMPLE" || p.projectState(o) == p.projectState(base) {
		t.Fatalf("wrong effective options %+v", o)
	}
	if data, _ := json.Marshal(o.resources); bytes.Contains(data, []byte(os.Getenv("SAMPLE"))) {
		t.Fatal("forwarded a value into the preset")
	}
	var buf bytes.Buffer
	if err := emitAliases([]string{"bash", "--preset", "work", "opencode2"}, &buf); err != nil || buf.String() != "alias opencode2='dam opencode2 --preset work --'\n" {
		t.Fatalf("alias %q %v", buf.String(), err)
	}
	if err := p.applyPreset(&options{host: true}, "work"); err == nil {
		t.Fatal("explicit host-state overrode private preset")
	}
	var withSSH options
	withSSH.ssh = true
	if err := p.applyPreset(&withSSH, "work"); err == nil {
		t.Fatal("SSH overrode offline preset")
	}
}

func TestPresetRejectsUnsafeSettings(t *testing.T) {
	p, project, file := presetFixture(t)
	for _, args := range []string{"--preset ../test", "--preset foo --preset bar", "--preset foo --stop", "--enter --preset foo"} {
		if _, err := parseLaunch("claude", strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, s := range []string{
		`null`, `{}`, `{"schema":2}`, `{"schema":1}{}`, `{"schema":1,"command":"bad"}`,
		`{"schema":1,"noNetwork":true,"noNetwork":false}`, `{"schema":1,"private":null}`,
		`{"schema":1,"Private":true}`, `{"schema":1,"env":["NIX_REMOTE"]}`,
		`{"schema":1,"env":["SECRET=bad"]}`, `{"schema":1,"grants":["keyring"]}`,
		`{"schema":1,"noNetwork":true,"grants":["display"]}`, `{"schema":1,"packages":["nixpkgs#hello"]}`,
		`{"schema":1,"shares":[{"path":"/","name":"a"}]}`,
		`{"schema":1,"shares":[{"path":"~/a","name":".."}]}`,
		`{"schema":1,"shares":[{"path":"~/a","name":"a","writable":false,"writable":true}]}`,
		`{"schema":1,"shares":[{"path":"~/a","name":"a"},{"path":"~/b","name":"a"}]}`,
		`{"schema":1,"shares":[{"path":"~/a","name":"a","target":"/bin/sh"}]}`,
		`{"schema":1}` + strings.Repeat(" ", 65536),
	} {
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		o := options{project: project}
		if err := p.applyPreset(&o, "work"); err == nil || o.preset != "" {
			t.Errorf("accepted %.90s", s)
		}
	}
	for _, path := range []string{"/tmp", "~/", "~/../x", "~/.ssh/id_test", "~/.codex/auth.json", "/run/docker.sock",
		"/proc/self", p.home, p.state + "/item", file, project, filepath.Dir(project), project + "/data", "relative", "~/a\nb"} {
		if _, err := p.sharePath(path, project); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	target := filepath.Join(project, "policy.json")
	if err := os.WriteFile(target, []byte(`{"schema":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	if err := p.applyPreset(&options{project: project}, "work"); err == nil {
		t.Fatal("followed project preset")
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err := p.presetNames(); err == nil {
		t.Fatal("relative config dir")
	}
}

func TestPresetReview(t *testing.T) {
	d := newTestUI(t)
	p, project, file := presetFixture(t)
	d.root, d.project = p, project
	t.Setenv("SAMPLE", "not-a-real-token")
	if err := writeJSON(file, preset{Schema: 1, Private: true, Env: []string{"SAMPLE"},
		Shares: []share{{Path: "~/documents", Name: "docs", Writable: true}}}); err != nil {
		t.Fatal(err)
	}
	d.key("enter")
	d.key("c")
	d.render(50, 10, false)
	if d.reviewReady || d.key("y").foreground != nil {
		t.Fatal("started with hidden access")
	}
	d.key("page-down")
	d.key("page-down")
	rows := d.render(50, 10, false)
	if !d.reviewReady {
		t.Fatalf("cannot launch after scroll %q", rows)
	}
	d.scroll = 0
	shown := strings.Join(d.render(100, 24, false), "\n")
	if !strings.Contains(shown, "Writable") || !strings.Contains(shown, "SAMPLE") || strings.Contains(shown, os.Getenv("SAMPLE")) {
		t.Fatal(shown)
	}
	d.key("esc")
	if d.dialog != "launch" || d.launch.preset != "" || d.launch.private {
		t.Fatal("canceled preset leaked")
	}
}
