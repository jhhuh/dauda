package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestAliasInput(t *testing.T) {
	t.Setenv("GH_TOKEN", "should not be printed")
	for _, args := range [][]string{
		{"--shell", "bogus"}, {"zsh", "claude", "bogus"}, {"fish", "--profile", "'$(echo injected)'"},
		{"--profile", ""}, {"--profile", "../x"}, {"--", "./agent"}, {"--no-network", "--nix"},
		{"claude", "--private"}, {"--env", "$(whoami)"}, {"--shell", "echo hello"},
	} {
		var b bytes.Buffer
		if err := emitAliases(args, &b); err == nil || b.Len() != 0 {
			t.Errorf("unexpected alias for %q: %q, %v", args, b.String(), err)
		}
	}
	var b bytes.Buffer
	if err := emitAliases([]string{"--shell", "fish", "--gh-token", "--private", "claude"}, &b); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "alias claude 'dam claude ") || !strings.HasSuffix(b.String(), "--'\n") || strings.Contains(b.String(), os.Getenv("GH_TOKEN")) {
		t.Fatalf("unexpected output %s", b.String())
	}
}

func newTestUI(t *testing.T) *dashboard {
	t.Helper()
	tmp := t.TempDir()
	d := &dashboard{root: paths{home: filepath.Join(tmp, "home"), state: filepath.Join(tmp, "state"), profile: "default"}, project: filepath.Join(tmp, "test project")}
	if err := os.MkdirAll(d.project, 0700); err != nil {
		t.Fatal(err)
	}
	d.reload()
	return d
}

func TestLocalDashboard(t *testing.T) {
	d := newTestUI(t)
	if !d.onPins || len(d.live) > 0 || len(d.pins) != len(agents) {
		t.Fatalf("initial state: %+v", d)
	}
	var out bytes.Buffer
	if err := d.snapshot(&out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b") || strings.Count(out.String(), "unselected") != len(agents) {
		t.Fatalf("snapshot %q", out.String())
	}
	if _, err := os.Stat(d.root.state); !os.IsNotExist(err) {
		t.Fatal("reading state created pins or cache")
	}
	if err := os.MkdirAll(filepath.Join(d.root.state, "profiles", "trial"), 0700); err != nil {
		t.Fatal(err)
	}
	d.reload()
	d.key("p")
	d.key("p")
	if d.profile != "trial" || len(d.pins) != 4 || d.pins[d.selPin].profile != "trial" {
		t.Fatal("wrong profile")
	}
	d.key("j")
	d.key("down")
	d.key("enter")
	if d.dialog != "launch" || d.launch.agent != "opencode2" || d.launch.profile != "trial" || !d.launch.fresh || d.launch.private {
		t.Fatalf("bad launch: %+v", d.launch)
	}
	d.key("p")
	d.key("s")
	d.key("n")
	if !d.launch.private || !d.launch.shell || d.launch.nix == (offline == "true") {
		t.Fatalf("wrong grants %+v", d.launch)
	}
	d.key("o")
	d.key("n")
	if !d.launch.noNet || d.launch.nix {
		t.Fatal("offline launch requested daemon")
	}
	d.key("esc")
	if d.dialog != "" {
		t.Fatal("cancel failed")
	}
	d.key("u")
	if d.dialog != "update" || d.key("enter").work != nil || d.dialog != "" {
		t.Fatal("Enter must cancel a pin change")
	}
	d.key("u")
	change := d.key("y")
	if change.work == nil {
		t.Fatal("missing update action")
	}
	dir := filepath.Join(d.root.state, "profiles", "trial", "opencode2")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "selection.json"), generations{Current: "build-raced"}); err != nil {
		t.Fatal(err)
	}
	if _, err := change.work(context.Background()); err == nil || !strings.Contains(err.Error(), "pin changed") {
		t.Fatalf("changed target accepted: %v", err)
	}
	d.reload()
	if d.pins[d.selPin].status() != "pin error" {
		t.Fatal("broken pin displayed as healthy")
	}
	d.key("b")
	if d.dialog != "" || !strings.Contains(d.message, "No previous") {
		t.Fatal("missing rollback allowed")
	}
}

func TestDashboardBoundaries(t *testing.T) {
	d := newTestUI(t)
	d.live = []session{{ID: "codex-12", Profile: "trial", Agent: "codex", Project: "/some/작은 프로젝트", Private: true, NoNetwork: true},
		{ID: "shell-13", Profile: "default", Agent: "shell", Project: "/tmp/other"}}
	d.onPins = false
	d.key("x")
	d.live = d.live[1:]
	d.selSession = 0
	if d.target.ID != "codex-12" || d.dialog != "stop" {
		t.Fatal("confirmation moved to a different target")
	}
	d.key("n")
	if d.dialog != "" {
		t.Fatal("stop confirmation not canceled")
	}
	d.key("x")
	if d.key("enter").work != nil || d.message != "" {
		t.Fatal("unexpected stop action")
	}
	d.key("tab")
	d.key("end")
	if !d.onPins || d.pins[d.selPin].agent != "codex" {
		t.Fatal("tab or end navigation failed")
	}
	d.key("tab")
	if d.onPins || d.key("enter").foreground == nil {
		t.Fatal("enter did not request attached shell")
	}
	d.key("s")
	if d.launch.agent != "shell" || !d.launch.shell {
		t.Fatal("expected a bare shell")
	}
}

func TestDashboardInstances(t *testing.T) {
	d := newTestUI(t)
	d.live = []session{
		{ID: "opencode2-1000000001", Agent: "opencode2", Profile: "default", Project: d.project,
			Private: true, NoNetwork: true, Mode: "shell", HasGrants: true, Grants: []string{"git"}},
		{ID: "opencode2-1000000002", Agent: "opencode2", Profile: "other", Project: d.project},
		{ID: "opencode2-1000000003", Agent: "opencode2", Profile: "default", Project: d.project, Status: "renewal available"},
	}
	d.key("v")
	if !d.onPins || !strings.Contains(d.message, "No instances") {
		t.Fatal("unrelated package acquired an instance")
	}
	for i, pin := range d.pins {
		if pin.agent == "opencode2" {
			d.selPin = i
			d.pins[i].live = 2
		}
	}
	d.key("i")
	info := strings.Join(d.render(90, 40, false), "\n")
	if !strings.Contains(info, d.live[0].ID) || strings.Contains(info, d.live[1].ID) || !strings.Contains(info, d.live[2].ID) {
		t.Fatalf("package details showed wrong instances: %s", info)
	}
	d.key("esc")
	for _, want := range []int{0, 2, 0} {
		d.key("v")
		if d.onPins || d.selSession != want {
			t.Fatalf("wanted instance %d, selected %d", want, d.selSession)
		}
	}
	for _, n := range []int{40, 60, 80, 110} {
		table := strings.Join(d.render(n, 26, false), "\n")
		for _, s := range d.live {
			if !strings.Contains(table, s.ID) {
				t.Fatalf("missing ID at width %d: %s", n, table)
			}
		}
	}
	d.project = "/not-the-instance-project"
	d.key("n")
	o := d.launch
	if !o.fresh || !o.private || !o.noNet || !o.shell || o.hasGrants() || o.project != d.live[0].Project || o.agent != "opencode2" {
		t.Fatalf("unexpected sibling launch %+v", o)
	}
}

func TestDashboardLayout(t *testing.T) {
	d := newTestUI(t)
	bad := "long" + strings.Repeat("벽", 40) + "\x1b]52;c;INJECT\a\n\t\r\u202e"
	d.project = bad
	for i := range 40 {
		d.live = append(d.live, session{ID: fmt.Sprintf("codex-%d%s", i, bad), Endpoint: "unix:///tmp/x", Agent: "codex", Profile: "default", Project: bad, Started: time.Now(), Status: "renewal available", Mode: "server", HasGrants: true, Grants: []string{"env", "git", "nix"}})
	}
	d.selSession = 39
	d.target = d.live[39]
	d.pin = d.pins[1]
	d.launch = options{agent: "codex", profile: "default", project: bad}
	d.pins[1].Official = release{Version: "2.9.0", Checked: time.Now()}
	d.pins[1].Numtide = release{Version: "2.8.0", Checked: time.Now()}
	d.pins = append(d.pins, d.pins...)
	if renew, _, wait := d.counts(); renew != 40 || wait != 1 {
		t.Fatalf("counts %d %d", renew, wait)
	}
	sgr := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, cols := range []int{1, 25, 40, 50, 55, 59, 62, 68, 80, 85, 90, 100, 126, 161} {
		for _, height := range []int{1, 9, 10, 13, 14, 16, 20, 23, 24, 30, 45} {
			for _, dialog := range []string{"", "info", "help", "launch", "update", "rollback", "stop"} {
				d.dialog = dialog
				d.onPins = height%2 == 0
				d.scroll = 100
				rows := d.render(cols, height, true)
				if len(rows) > height {
					t.Fatalf("%dx%d %s: %d rows", cols, height, dialog, len(rows))
				}
				for _, row := range rows {
					stripped := sgr.ReplaceAllString(row, "")
					if width(stripped) > max(1, cols-2) || uiText(stripped) != stripped {
						t.Fatalf("%dx%d %s: bad row %q (%d cells)", cols, height, dialog, stripped, width(stripped))
					}
				}
			}
		}
	}
	if width("담") != 2 || width("다우다") != 6 || width("e\u0301") != 1 {
		t.Fatal("wrong terminal cell width")
	}
}
