package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

type agentSpec struct {
	attr       string
	releaseURL string
	env        []string
}

var agentNames = []string{"claude", "opencode", "opencode2", "codex"}

var agents = map[string]agentSpec{
	"claude":    {"claude-code", "https://registry.npmjs.org/@anthropic-ai/claude-code/latest", []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"}},
	"codex":     {"codex", "https://registry.npmjs.org/@openai/codex/latest", []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL"}},
	"opencode":  {"opencode", "https://api.github.com/repos/anomalyco/opencode/releases/latest", nil},
	"opencode2": {"opencode2", "https://registry.npmjs.org/@opencode/cli/latest", nil},
}

type artifact struct {
	Schema     int    `json:"schema"`
	StorePath  string `json:"storePath"`
	Executable string `json:"executable"`
}

const storeRoot = "/nix/store"

var validStore = regexp.MustCompile("^" + storeRoot + "/[0-9abcdfghijklmnpqrsvwxyz]{32}-[a-zA-Z0-9+._?=-]+$")
var profileName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$")
var validRev = regexp.MustCompile("^[0-9a-f]{40}$")

func readArtifact(link, agent string) (artifact, error) {
	path, err := os.Readlink(link)
	if err != nil {
		return artifact{}, err
	}
	if !validStore.MatchString(path) {
		return artifact{}, fmt.Errorf("invalid Nix output %q", path)
	}
	a := artifact{1, path, "bin/" + agent}
	entry := path + "/" + a.Executable
	if err := checkStoreExecutable(storeRoot, entry); err != nil {
		return artifact{}, fmt.Errorf("invalid Nix executable %q: %w", entry, err)
	}
	return a, nil
}

// A final path inside the store is insufficient if an earlier link points
// through mutable host state. Walk in lookup order, including each "..".
// Nix outputs often contain absolute links into other store outputs.
func checkStoreExecutable(store, entry string) error {
	return checkStorePath(store, entry, false)
}

func checkStoreDirectory(store, entry string) error {
	return checkStorePath(store, entry, true)
}

func checkStorePath(store, entry string, directory bool) error {
	root, err := os.OpenRoot(store)
	if err != nil {
		return err
	}
	defer root.Close()
	outside := errors.New("path leaves the Nix store")
	rel, ok := strings.CutPrefix(entry, store+"/")
	if !ok {
		return outside
	}
	pending := strings.Split(rel, "/")
	dir := "."
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if dir == "." {
				return outside
			}
			dir = filepath.Dir(dir)
			continue
		}
		if dir == "." && !validStore.MatchString(storeRoot+"/"+part) {
			return fmt.Errorf("invalid store object %q", part)
		}
		name := filepath.Join(dir, part)
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		switch {
		case st.Mode()&os.ModeSymlink != 0:
			links++
			if links > 40 {
				return syscall.ELOOP
			}
			target, err := root.Readlink(name)
			if err != nil {
				return err
			}
			if filepath.IsAbs(target) {
				target, ok = strings.CutPrefix(target, store+"/")
				if !ok {
					return outside
				}
				dir = "."
			}
			pending = append(strings.Split(target, "/"), pending...)
		case st.IsDir():
			dir = name
		case len(pending) != 0:
			return syscall.ENOTDIR
		case directory:
			return syscall.ENOTDIR
		case st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0:
			return nil
		default:
			return errors.New("expected a regular executable file")
		}
	}
	if directory && dir != "." {
		return nil
	}
	return errors.New("executable resolves to a directory")
}

func lock(dir string) (*os.File, error) {
	return lockWith(dir, syscall.LOCK_EX)
}

func lockWith(dir string, mode int) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), mode); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func writeJSON(path string, value any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(value); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type generations struct {
	Current, Previous string
	Hold              bool
}

func (p paths) pinDir(agent string) string {
	return filepath.Join(p.state, "profiles", p.profile, agent)
}

func readGenerations(dir string) (generations, error) {
	var g generations
	b, err := os.ReadFile(filepath.Join(dir, "selection.json"))
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return g, err
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return g, err
	}
	for _, v := range []string{g.Current, g.Previous} {
		if v != "" && (!strings.HasPrefix(v, "build-") || filepath.Base(v) != v) {
			return g, errors.New("invalid generation name")
		}
	}
	return g, nil
}

func (p paths) pinned(agent string) (artifact, error) {
	dir := p.pinDir(agent)
	g, err := readGenerations(dir)
	if err != nil {
		return artifact{}, err
	}
	if g.Current == "" {
		return artifact{}, os.ErrNotExist
	}
	return readArtifact(filepath.Join(dir, g.Current, "package"), agent)
}

func addRoot(path, output string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("refusing to overwrite %s", path)
	}
	c := exec.Command(nixBin+"/nix-store", "--add-root", path, "--realise", output)
	c.Stderr = os.Stderr
	return c.Run()
}

// Build into a new, permanent indirect GC root. Switch the small pointer file
// only after validating the package. Renaming the root itself would break GC.
func buildAgent(ctx context.Context, dir, agent, source string, refresh bool, log io.Writer) (string, artifact, error) {
	gen, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", artifact{}, err
	}
	link := filepath.Join(gen, "package")
	if source == "" {
		source = "github:numtide/llm-agents.nix#" + agents[agent].attr
	}
	fmt.Fprintf(log, "dam: resolving %s\n", source)
	args := []string{"--extra-experimental-features", "nix-command flakes", "build", "--no-write-lock-file", "--out-link", link}
	if refresh {
		args = append(args, "--refresh")
	}
	args = append(args, "--", source)
	c := exec.CommandContext(ctx, nixBin+"/nix", args...)
	c.Stderr = log
	if err = c.Run(); err != nil {
		os.RemoveAll(gen)
		return "", artifact{}, fmt.Errorf("building %s: %w", agent, err)
	}
	a, err := readArtifact(link, agent)
	if err != nil {
		os.RemoveAll(gen)
		return "", artifact{}, err
	}
	return filepath.Base(gen), a, nil
}

func (p paths) selectAgent(agent, method, source, out string) (artifact, error) {
	return p.selectPackage(context.Background(), agent, pinRequest{method: method, source: source, out: out})
}

type pinRequest struct {
	method, source, out string
	auto                *releases
	// An interactive confirmation refers to a specific pair of generations.
	expected       *generations
	expectedOutput string
}

func (p paths) selectPackage(ctx context.Context, agent string, req pinRequest) (artifact, error) {
	method, source, out, auto := req.method, req.source, req.out, req.auto
	dir := p.pinDir(agent)
	mode, log := syscall.LOCK_EX, io.Writer(os.Stderr)
	if req.expected != nil {
		mode |= syscall.LOCK_NB
		log = io.Discard
	}
	l, err := lockWith(dir, mode)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return artifact{}, errors.New("another command is changing this pin")
	}
	if err != nil {
		return artifact{}, err
	}
	defer l.Close()
	g, err := readGenerations(dir)
	if err != nil {
		return artifact{}, err
	}
	if req.expected != nil && g != *req.expected {
		return artifact{}, errors.New("pin changed since confirmation, review it again")
	}
	if err := ctx.Err(); err != nil {
		return artifact{}, err
	}
	read := func(name string) (artifact, error) { return readArtifact(filepath.Join(dir, name, "package"), agent) }
	var a artifact
	// Recheck the selection under the lock. A concurrent rollback must
	// take precedence over a watcher that just finished fetching metadata.
	if auto != nil {
		if g.Current == "" || g.Hold {
			return a, nil
		}
		a, err = read(g.Current)
		if err != nil || !auto.canUpgrade(agent, a) {
			return a, err
		}
		source = "github:numtide/llm-agents.nix/" + auto.Numtide.Rev + "#" + agents[agent].attr
		req.expectedOutput = auto.Numtide.Path
	}
	switch {
	case method == "rollback":
		if g.Previous == "" {
			return a, errors.New("no previous package for " + agent)
		}
		a, err = read(g.Previous)
		if err != nil {
			return a, err
		}
		g.Previous, g.Current = g.Current, g.Previous
		g.Hold = true
		err = writeJSON(filepath.Join(dir, "selection.json"), g)
	case method == "update" || g.Current == "":
		name, candidate, e := buildAgent(ctx, dir, agent, source, method == "update" && source == "", log)
		if e != nil {
			return a, e
		}
		a = candidate
		if ctx.Err() != nil {
			os.RemoveAll(filepath.Join(dir, name))
			return artifact{}, ctx.Err()
		}
		if req.expectedOutput != "" && a.StorePath != req.expectedOutput {
			os.RemoveAll(filepath.Join(dir, name))
			return artifact{}, errors.New("built package differs from the checked Numtide output")
		}
		old, e := read(g.Current)
		if e == nil && old == a {
			os.RemoveAll(filepath.Join(dir, name))
			if g.Hold {
				g.Hold = false
				err = writeJSON(filepath.Join(dir, "selection.json"), g)
			}
		} else {
			oldPrev := g.Previous
			g.Hold = false
			g.Previous, g.Current = g.Current, name
			err = writeJSON(filepath.Join(dir, "selection.json"), g)
			if err == nil && oldPrev != "" && oldPrev != g.Previous {
				os.RemoveAll(filepath.Join(dir, oldPrev))
			}
		}
	default:
		a, err = read(g.Current)
	}
	if err != nil {
		return artifact{}, err
	}
	if out != "" {
		err = addRoot(out, a.StorePath)
	}
	return a, err
}

func (p paths) packageCommand(method string, args []string) error {
	if len(args) == 0 {
		return errors.New("expected an agent name")
	}
	agent := args[0]
	spec, ok := agents[agent]
	if !ok {
		return fmt.Errorf("unknown agent %q", agent)
	}
	var source, out string
	asJSON := false
	for i := 1; i < len(args); i++ {
		k := args[i]
		switch {
		case k == "--profile" && i+1 < len(args):
			i++
			p.profile = args[i]
			if !profileName.MatchString(p.profile) {
				return errors.New("invalid profile name")
			}
		case k == "--json":
			asJSON = true
		case k == "--out-link" && method == "realize" && i+1 < len(args):
			i++
			if args[i] == "" {
				return errors.New("empty --out-link")
			}
			abs, err := filepath.Abs(args[i])
			if err != nil {
				return err
			}
			out = abs
		case (k == "--rev" || k == "--from") && method == "update" && i+1 < len(args) && source == "":
			i++
			source = args[i]
			if source == "" {
				return errors.New("missing update source")
			}
			if k == "--rev" {
				if !validRev.MatchString(source) {
					return errors.New("use a full lowercase Git revision")
				}
				source = "github:numtide/llm-agents.nix/" + source + "#" + spec.attr
			}
		default:
			return fmt.Errorf("invalid or incomplete option %q for %s", k, method)
		}
	}
	a, err := p.selectAgent(agent, method, source, out)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(a)
	}
	fmt.Println(filepath.Join(a.StorePath, a.Executable))
	return nil
}
