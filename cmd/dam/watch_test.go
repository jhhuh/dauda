package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testRelease(v string) release {
	return release{
		Version: v,
		Path:    "/nix/store/" + strings.Repeat("a", 32) + "-opencode2-" + v,
		Rev:     strings.Repeat("1", 40),
		Checked: time.Now().UTC(),
	}
}

func TestReleaseDecisions(t *testing.T) {
	pin := artifact{StorePath: testRelease("2.6.9").Path}
	for _, tc := range []struct {
		pub, nix, status string
		auto             bool
	}{
		{"2.6.9", "2.6.9", "current", false},
		{"2.6.10", "2.6.9", "waiting for Numtide", false},
		{"2.6.10", "2.6.10", "update available", true},
		{"2.7.0", "2.6.10", "update available, waiting for Numtide", true},
		{"2.6.9", "2.6.10", "update available, catalog ahead", false},
		{"2.6.8", "2.6.8", "pin ahead", false},
	} {
		r := releases{testRelease(tc.pub), testRelease(tc.nix)}
		if status := r.status("opencode2", pin); status != tc.status || r.canUpgrade("opencode2", pin) != tc.auto {
			t.Errorf("official %s, catalog %s: %q auto %t", tc.pub, tc.nix, status, r.canUpgrade("opencode2", pin))
		}
	}
	r := releases{testRelease("2.6.9"), testRelease("2.6.9")}
	r.Numtide.Path = strings.Replace(r.Numtide.Path, "aaaa", "bbbb", 1)
	if r.status("opencode2", pin) != "different build" || r.canUpgrade("opencode2", pin) {
		t.Fatal("same version with another output must be reviewed manually")
	}
	for _, bad := range []string{"", "v2.7.0", "2.7.0-beta", "1", "\\t", "2.70000000000000000000000000000000000.2"} {
		if newer(bad, "1.1.1") || newer("2.6.9", bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestStaleReport(t *testing.T) {
	p := paths{state: t.TempDir(), profile: "trial"}
	if err := os.MkdirAll(filepath.Dir(p.releaseFile("opencode2")), 0700); err != nil {
		t.Fatal(err)
	}
	fresh := releases{testRelease("2.7.0"), testRelease("2.6.10")}
	row, err := p.check("opencode2", fresh, true)
	if err != nil || row.Error != "" || row.Pin != "" {
		t.Fatalf("must not install unselected packages: %+v %v", row, err)
	}
	changed := row
	changed.Numtide.Rev = strings.Repeat("b", 40)
	changed.Official.Checked = time.Now().Add(time.Minute)
	if changed.changed(row) {
		t.Fatal("unrelated catalog change triggered notification")
	}
	changed.Numtide.Path = strings.Replace(row.Numtide.Path, "aaaa", "bbbb", 1)
	if !changed.changed(row) {
		t.Fatal("missed same-version rebuild")
	}
	for _, source := range []string{"publisher", "catalog"} {
		errResult := release{Failure: "offline"}
		failed := fresh
		if source == "publisher" {
			failed.Official = errResult
		} else {
			failed.Numtide = errResult
		}
		stale, err := p.check("opencode2", failed, false)
		if err != nil || !strings.Contains(stale.Status, "stale") || !stale.changed(row) || stale.Numtide.Checked != row.Numtide.Checked || stale.Official.Version != row.Official.Version {
			t.Errorf("%s failed: %+v %v", source, stale, err)
		}
		if stale.canUpgrade("opencode2", artifact{StorePath: testRelease("2.6.9").Path}) {
			t.Fatal("automatic upgrade with stale metadata")
		}
	}
	fresh.Numtide.Checked = time.Now().Add(-25 * time.Hour)
	if !fresh.Numtide.stale() {
		t.Fatal("old cache remains current")
	}
}

func TestReportRunning(t *testing.T) {
	row := report{Agent: "opencode2", Profile: "trial", Pin: testRelease("2.7.0").Path, Status: "current"}
	s := session{Agent: "opencode2", Profile: "trial", Version: "2.6.7", Artifact: artifact{StorePath: testRelease("2.6.7").Path}}
	other := s
	other.Profile = "default"
	row.running([]session{s, other})
	if row.Running != "2.6.7" || row.Status != "renewal available" {
		t.Fatalf("wrong live versions: %+v", row)
	}
}

func TestWatchOptions(t *testing.T) {
	p := paths{state: t.TempDir(), profile: "default"}
	for _, raw := range []string{"--auto-upgrade", "--profile trial --auto-upgrade", "codex --auto-upgrade", "unknown", "--profile ../dir", "--interval 1s", "--once bad"} {
		if err := p.watch(strings.Fields(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
