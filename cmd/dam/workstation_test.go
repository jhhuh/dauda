package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestSharingBundles(t *testing.T) {
	for _, tc := range []struct {
		args                string
		shareState, forward bool
	}{
		{"", true, true}, {"--shared", true, true}, {"--host-state", true, true},
		{"--private", false, false}, {"--no-shared", false, false},
		{"--shared=false", false, false}, {"--no-agent-state", false, true},
		{"--no-agent-state --shared", false, true},
		{"--shared --no-provider-env", true, false},
		{"--no-provider-env --host-state", true, false},
		{"--agent-state --no-shared", true, false},
		{"--private --provider-env", false, true},
		{"--no-agent-state --no-provider-env", false, false},
	} {
		for _, mode := range []string{"", "--workstation", "--no-workstation"} {
			o, err := parseLaunch("claude", strings.Fields(mode+" "+tc.args))
			if err != nil || o.private == tc.shareState || o.shareProviderEnv() != tc.forward ||
				o.fresh || o.profile != "default" || o.gh || o.git != (mode == "--workstation") {
				t.Fatalf("mode %q args %q: %+v %v", mode, tc.args, o, err)
			}
		}
	}
}

func TestWorkstationSelections(t *testing.T) {
	orig := offline
	defer func() { offline = orig }()
	offline = "false"
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "SSH_AUTH_SOCK"} {
		t.Setenv(k, "")
	}
	for _, agent := range agentNames {
		o, err := parseLaunch(agent, []string{"--workstation", "--no-nix", "--no-gpu"})
		if err != nil || !slices.Equal(o.grants(), []string{"git", "gh-config"}) {
			t.Fatalf("headless %s: %q %v", agent, o.grants(), err)
		}
		o, err = parseLaunch(agent, strings.Fields("--no-workstation --git --ssh-agent --display"))
		if err != nil || !slices.Equal(o.grants(), []string{"git", "ssh-agent", "display"}) {
			t.Fatalf("explicit %s: %q %v", agent, o.grants(), err)
		}
		for _, g := range o.grantFlags() {
			o, err := parseLaunch(agent, []string{"--no-" + g.name, "--workstation"})
			if err != nil || slices.Contains(o.grants(), g.name) {
				t.Fatalf("omitting %s: %q %v", g.name, o.grants(), err)
			}
		}
	}
	offline = "true"
	o, err := parseLaunch("claude", []string{"--workstation", "--network", "--no-gpu"})
	if err != nil || !o.noNet || !slices.Equal(o.grants(), []string{"git", "gh-config"}) {
		t.Fatalf("forced offline: %+v %v", o, err)
	}
	var out bytes.Buffer
	if err := emitAliases([]string{"--network", "claude"}, &out); err != nil || !strings.Contains(out.String(), "--no-network") {
		t.Fatalf("lost forced offline mode: %q %v", out.String(), err)
	}
}

func TestBundleConflicts(t *testing.T) {
	for _, args := range []string{
		"--shared --private", "--shared --no-shared", "--no-shared --host-state",
		"--no-workstation --workstation", "--no-workstation --workstation=true",
		"--no-nix --nix", "--git --no-git", "--audio=false --audio",
		"--agent-state --no-agent-state", "--provider-env --no-provider-env",
		"--no-network --network", "--workstation --no-network --nix",
		"--workstation --preset other", "--no-git --preset other",
		"--no-new --preset work", "--no-tmux --tmux",
	} {
		if _, err := parseLaunch("codex", strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
		var out bytes.Buffer
		if err := emitAliases(strings.Fields(args), &out); err == nil || out.Len() != 0 {
			t.Errorf("alias accepted %s: %q, %v", args, out.String(), err)
		}
	}
}

// Expanded commands must request the same resources as the portable aliases
// on the current host, even with mixed bundle and individual selections.
func TestAliasExplanation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "do-not-print-this")
	for _, args := range []string{
		"", "--no-workstation", "--private", "--no-shared --agent-state",
		"--no-workstation --no-shared --provider-env --git --new",
		"--no-agent-state --no-audio --no-gpu --no-network",
		"--shared --no-provider-env --profile trial --no-new --no-nix",
		"--workstation --no-display --no-ssh-agent --tmux --gh-token",
		"--no-git --no-gh-config --nix=false --no-shared --provider-env",
		"--preset work", "--private --preset work",
	} {
		for _, name := range agentNames {
			flags := append(strings.Fields(args), name)
			var alias, explain bytes.Buffer
			if err := emitAliases(flags, &alias); err != nil {
				t.Fatal(err)
			}
			if err := emitAliases(append([]string{"--explain"}, flags...), &explain); err != nil {
				t.Fatal(err)
			}
			_, cmd, ok := strings.Cut(strings.TrimSpace(alias.String()), "='dam "+name+" ")
			if !ok || strings.Contains(alias.String()+explain.String(), "do-not-print-this") {
				t.Fatalf("bad alias for %s", args)
			}
			a, err := parseLaunch(name, strings.Fields(strings.TrimSuffix(cmd, "'")))
			if err != nil {
				t.Fatal(err)
			}
			var expanded string
			for _, line := range strings.Split(strings.TrimSpace(explain.String()), "\n") {
				if !strings.HasPrefix(line, "# ") {
					t.Fatalf("executable explanation: %q", line)
				}
				if rest, ok := strings.CutPrefix(line, "# dam "+name+" "); ok {
					expanded = rest
				}
			}
			if expanded == "" || strings.Contains(expanded, "workstation") || strings.Contains(expanded, "shared") {
				t.Fatalf("missing expansion for %q: %q", args, explain.String())
			}
			b, err := parseLaunch(name, strings.Fields(expanded))
			if err != nil || a.accessRequest != b.accessRequest || a.host != b.host ||
				a.shareProviderEnv() != b.shareProviderEnv() || a.fresh != b.fresh ||
				a.profile != b.profile || a.preset != b.preset || a.tmux != b.tmux {
				t.Fatalf("%q != %q: %+v %+v %v", cmd, expanded, a, b, err)
			}
		}
	}
}
