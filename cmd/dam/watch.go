package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
)

// Release checks read publisher metadata and evaluate Numtide once per poll.
// Never run a package on the host to find its version.
type release struct {
	Version string    `json:"version,omitempty"`
	Path    string    `json:"path,omitempty"`
	Rev     string    `json:"rev,omitempty"`
	Checked time.Time `json:"checked"`
	Failure string    `json:"error,omitempty"`
}
type releases struct {
	Official release `json:"official"`
	Numtide  release `json:"numtide"`
}

var stableVersion = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

func versionOf(agent, path string) string {
	if !validStore.MatchString(path) {
		return ""
	}
	name := filepath.Base(path)[33:]
	v, ok := strings.CutPrefix(name, agents[agent].attr+"-")
	if !ok || !stableVersion.MatchString(v) {
		return ""
	}
	return v
}

func newer(a, b string) bool {
	if !stableVersion.MatchString(a) || !stableVersion.MatchString(b) {
		return false
	}
	parts := strings.Split(b, ".")
	for i, part := range strings.Split(a, ".") {
		x, _ := strconv.Atoi(part)
		y, _ := strconv.Atoi(parts[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func (r release) stale() bool {
	return r.Failure != "" || time.Since(r.Checked) > 24*time.Hour
}

func (r releases) canUpgrade(agent string, pin artifact) bool {
	n, o := r.Numtide, r.Official
	return !n.stale() && !o.stale() && validRev.MatchString(n.Rev) &&
		stableVersion.MatchString(o.Version) && !newer(n.Version, o.Version) &&
		versionOf(agent, n.Path) == n.Version && newer(n.Version, versionOf(agent, pin.StorePath))
}

func (r releases) status(agent string, pin artifact) string {
	n, o := r.Numtide, r.Official
	var status []string
	switch v := versionOf(agent, pin.StorePath); {
	case pin.StorePath == "":
		status = append(status, "unselected")
	case n.stale() || n.Path == pin.StorePath:
	case newer(n.Version, v):
		status = append(status, "update available")
	case newer(v, n.Version):
		status = append(status, "pin ahead")
	default:
		status = append(status, "different build")
	}
	if n.stale() || o.stale() {
		status = append(status, "stale")
	} else if newer(o.Version, n.Version) {
		status = append(status, "waiting for Numtide")
	} else if newer(n.Version, o.Version) {
		status = append(status, "catalog ahead")
	}
	if len(status) == 0 {
		return "current"
	}
	return strings.Join(status, ", ")
}

func fetchJSON(ctx context.Context, url string, dest any) error {
	// curl is already part of the sandbox toolset. Ignore ~/.curlrc.
	b, err := exec.CommandContext(ctx, tool("curl"), "-qfsS", "--max-time", "20", "--max-filesize", "2097152", url).Output()
	if err != nil {
		return fmt.Errorf("curl: %w", err)
	}
	return json.Unmarshal(b, dest)
}

func publisher(ctx context.Context, agent string) release {
	var data struct {
		Version string
		Tag     string `json:"tag_name"`
	}
	if err := fetchJSON(ctx, agents[agent].releaseURL, &data); err != nil {
		return release{Failure: err.Error()}
	}
	if agent == "opencode" {
		data.Version = strings.TrimPrefix(data.Tag, "v")
	}
	if stableVersion.MatchString(data.Version) {
		return release{Version: data.Version, Checked: time.Now().UTC()}
	}
	return release{Failure: "invalid release version"}
}

// 'path' avoids Nix coercing an outPath attrset to a string.
const catalogExpr = `
pkgs:
let
  select = name:
    let
      pkg = pkgs.${name};
      info = { inherit (pkg) version; path = pkg.outPath; };
      result = builtins.tryEval (builtins.deepSeq info info);
    in if builtins.hasAttr name pkgs && result.success then result.value else null;
in builtins.mapAttrs (name: _: select name) {
  claude-code = null; opencode = null; opencode2 = null; codex = null;
}`

func catalog(ctx context.Context) (map[string]release, error) {
	// Resolve the head explicitly. Nix may silently reuse a cached ref when
	// offline. Only evaluate a pinned, pure flake, and build that exact revision.
	var head struct{ Object struct{ SHA string } }
	if err := fetchJSON(ctx, "https://api.github.com/repos/numtide/llm-agents.nix/git/ref/heads/main", &head); err != nil {
		return nil, err
	}
	rev := head.Object.SHA
	if !validRev.MatchString(rev) {
		return nil, errors.New("invalid Numtide revision")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	source := "github:numtide/llm-agents.nix/" + rev + "#packages." + nixSystem
	c := exec.CommandContext(ctx, nixBin+"/nix", "--extra-experimental-features", "nix-command flakes", "eval", "--no-write-lock-file", "--json", source, "--apply", catalogExpr)
	b, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("nix eval: %w", err)
	}
	var packages map[string]release
	if err := json.Unmarshal(b, &packages); err != nil {
		return nil, err
	}
	out := map[string]release{}
	for agent, spec := range agents {
		r := packages[spec.attr]
		if r.Version == "" || versionOf(agent, r.Path) != r.Version {
			r = release{Failure: "package unavailable or unexpected output"}
		} else {
			r.Rev, r.Checked = rev, time.Now().UTC()
		}
		out[agent] = r
	}
	return out, nil
}

func (p paths) releaseFile(agent string) string {
	return filepath.Join(p.state, "releases", agent+".json")
}

func (p paths) cached(agent string) (r releases) {
	b, err := os.ReadFile(p.releaseFile(agent))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return releases{}
	}
	return r
}

func (r release) fallback(last release) release {
	if r.Failure == "" {
		return r
	}
	last.Failure = r.Failure
	return last
}

func (r release) label() string {
	if r.Version == "" {
		return "?"
	}
	if r.stale() {
		return r.Version + " (last " + r.Checked.UTC().Format(time.RFC3339) + ")"
	}
	return r.Version
}

type report struct {
	Agent   string `json:"agent"`
	Profile string `json:"profile"`
	releases
	Pin     string `json:"storePath,omitempty"`
	Pinned  string `json:"pinned,omitempty"`
	Running string `json:"running,omitempty"`
	Hold    bool   `json:"hold,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

func fetchReleases(ctx context.Context, names []string) []releases {
	out := make([]releases, len(names))
	var wg sync.WaitGroup
	for i, agent := range names {
		wg.Go(func() { out[i].Official = publisher(ctx, agent) })
	}
	packages, err := catalog(ctx)
	wg.Wait()
	for i, agent := range names {
		out[i].Numtide = packages[agent]
		if err != nil {
			out[i].Numtide = release{Failure: err.Error()}
		}
	}
	return out
}

func (p paths) cacheReleases(agent string, fresh releases) (releases, error) {
	old := p.cached(agent)
	r := releases{fresh.Official.fallback(old.Official), fresh.Numtide.fallback(old.Numtide)}
	if err := os.MkdirAll(filepath.Dir(p.releaseFile(agent)), 0700); err != nil {
		return r, err
	}
	return r, writeJSON(p.releaseFile(agent), r)
}

func (p paths) check(agent string, fresh releases, auto bool) (report, error) {
	r, err := p.cacheReleases(agent, fresh)
	if err != nil {
		return report{}, err
	}
	row := report{Agent: agent, Profile: p.profile, releases: r}
	if auto {
		if _, err := p.selectPackage(context.Background(), agent, pinRequest{method: "update", auto: &r}); err != nil {
			row.Error = err.Error()
		}
	}
	g, err := readGenerations(p.pinDir(agent))
	if err != nil {
		return row, err
	}
	row.Hold = g.Hold
	var pin artifact
	if g.Current != "" {
		pin, err = readArtifact(filepath.Join(p.pinDir(agent), g.Current, "package"), agent)
		if err != nil {
			return row, err
		}
		row.Pin = pin.StorePath
		row.Pinned = versionOf(agent, row.Pin)
		if row.Pinned == "" {
			row.Pinned = "custom"
		}
	}
	row.Status = r.status(agent, pin)
	if row.Hold {
		row.Status += ", auto-upgrade paused"
	}
	return row, nil
}

func (r report) changed(last report) bool {
	// Refresh timestamps and unrelated catalog commits are not release events.
	for _, v := range []*report{&r, &last} {
		v.Numtide.Rev = ""
		v.Numtide.Checked, v.Official.Checked = time.Time{}, time.Time{}
	}
	return r != last
}

func (r *report) running(live []session) {
	var versions []string
	renew := false
	for _, s := range live {
		if s.Agent != r.Agent || s.Profile != r.Profile {
			continue
		}
		version := s.Version
		if version == "" {
			version = "custom"
		}
		versions = append(versions, version)
		renew = renew || (r.Pin != "" && r.Pin != s.Artifact.StorePath)
	}
	r.Running = strings.Join(versions, ", ")
	if renew {
		if r.Status == "current" {
			r.Status = "renewal available"
		} else {
			r.Status += ", renewal available"
		}
	}
}

func (p paths) watch(args []string) error {
	names := agentNames
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if _, ok := agents[args[0]]; !ok {
			return fmt.Errorf("unknown agent %q", args[0])
		}
		names, args = args[:1], args[1:]
	}
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	once := fs.Bool("once", false, "")
	asJSON := fs.Bool("json", false, "")
	interval := fs.Duration("interval", 30*time.Minute, "")
	profile := fs.String("profile", "", "")
	auto := fs.Bool("auto-upgrade", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *interval < 5*time.Minute {
		return errors.New("usage: dam watch [AGENT] [--profile NAME] [--once] [--json] [--auto-upgrade] [--interval 30m] (minimum 5m)")
	}
	if *auto && (len(names) != 1 || *profile == "") {
		return errors.New("--auto-upgrade needs one agent and an explicit --profile")
	}
	if *profile != "" {
		if !profileName.MatchString(*profile) {
			return errors.New("invalid profile name")
		}
		p.profile = *profile
	}
	last := map[string]report{}
	for {
		fresh := fetchReleases(context.Background(), names)
		live, e := p.sessions()
		if e != nil {
			return e
		}
		header, failed := false, false
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		for i, agent := range names {
			row, e := p.check(agent, fresh[i], *auto)
			if e != nil {
				return e
			}
			row.running(live)
			failed = failed || row.Error != "" || row.Official.stale() || row.Numtide.stale()
			if !row.changed(last[agent]) {
				continue
			}
			last[agent] = row
			if *asJSON {
				if e := json.NewEncoder(os.Stdout).Encode(row); e != nil {
					return e
				}
				continue
			}
			if !header {
				fmt.Fprintln(w, "AGENT\tPROFILE\tOFFICIAL\tNUMTIDE\tPINNED\tRUNNING\tSTATUS")
				header = true
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", agent, p.profile, row.Official.label(), row.Numtide.label(), row.Pinned, row.Running, row.Status)
			for _, f := range []struct{ k, v string }{{"publisher", row.Official.Failure}, {"Numtide", row.Numtide.Failure}, {"upgrade", row.Error}} {
				if f.v != "" {
					fmt.Fprintf(os.Stderr, "dam: %s %s: %s\n", agent, f.k, f.v)
				}
			}
		}
		if e := w.Flush(); e != nil {
			return e
		}
		if *once {
			if failed {
				return errors.New("one or more release checks or upgrades failed")
			}
			return nil
		}
		time.Sleep(*interval)
	}
}
