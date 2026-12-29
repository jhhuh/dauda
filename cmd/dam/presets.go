package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const presetsHelp = `Usage: dam presets [NAME]

List user presets or print the contents of a validated preset as JSON.
Read from $XDG_CONFIG_HOME/dauda/presets/NAME.json (default ~/.config).
Example for review.json:

  {"schema":1,"private":true,"noNetwork":true,"grants":["git"],
   "shares":[{"name":"docs","path":"~/Documents/reference"}]}

  dam opencode2 --preset review ./project
  dam shell --preset review ./project

Each use starts a new instance. Named shares appear under /run/dauda/shares/
and are read-only unless writable is true. Use env for variable names only,
packages for trusted Nix store outputs, and grants for any of git, gh-config,
gh-token, ssh-agent, nix, display, audio or gpu. See the README for Nix examples.
`

// A preset can only add typed resources and restrictions. It cannot select
// the agent, change the project, override the entry point or run a host hook.
type preset struct {
	Schema    int      `json:"schema"`
	Private   bool     `json:"private,omitempty"`
	NoNetwork bool     `json:"noNetwork,omitempty"`
	Grants    []string `json:"grants,omitempty"`
	Env       []string `json:"env,omitempty"`
	Packages  []string `json:"packages,omitempty"`
	Shares    []share  `json:"shares,omitempty"`
}

const sharesDir = "/run/dauda/shares"

type share struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Writable bool   `json:"writable,omitempty"`
}

// Access settings must be unambiguous. The default JSON decoder matches
// keys case-insensitively, silently overwrites duplicates and ignores null
// for booleans. None of those are appropriate for a permission decision.
func decodeFields(data []byte, fields map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("expected a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key := tok.(string)
		dest, ok := fields[key]
		if !ok {
			return fmt.Errorf("unknown or duplicate field %q", key)
		}
		delete(fields, key)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		if bytes.Equal(value, []byte("null")) {
			return fmt.Errorf("field %q cannot be null", key)
		}
		if err := json.Unmarshal(value, dest); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

func (r *preset) UnmarshalJSON(data []byte) error {
	return decodeFields(data, map[string]any{
		"schema": &r.Schema, "private": &r.Private, "noNetwork": &r.NoNetwork,
		"grants": &r.Grants, "env": &r.Env, "packages": &r.Packages, "shares": &r.Shares,
	})
}

func (s *share) UnmarshalJSON(data []byte) error {
	return decodeFields(data, map[string]any{"name": &s.Name, "path": &s.Path, "writable": &s.Writable})
}

func (s share) label() string {
	if s.Writable {
		return "rw " + s.Name
	}
	return "ro " + s.Name
}

func (p paths) presetsDir() string {
	return filepath.Join(p.xdg("CONFIG", ".config"), "dauda", "presets")
}

func (p paths) presetNames() ([]string, error) {
	dir := p.presetsDir()
	if !filepath.IsAbs(dir) {
		return nil, errors.New("XDG_CONFIG_HOME must be absolute")
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if ok && !f.IsDir() && profileName.MatchString(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

func (p paths) presets(args []string) error {
	switch len(args) {
	case 0:
		names, err := p.presetNames()
		if err != nil {
			return err
		}
		if len(names) == 0 {
			fmt.Println("No presets in", p.presetsDir(), "(see dam presets --help)")
		}
		for _, name := range names {
			fmt.Println(name)
		}
		return nil
	case 1:
		if args[0] == "--help" || args[0] == "-h" {
			fmt.Print(presetsHelp)
			return nil
		}
		var o options
		if err := p.applyPreset(&o, args[0]); err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(o.resources)
	default:
		return errors.New("usage: dam presets [NAME]")
	}
}

func (p paths) readPreset(name, project string) (preset, error) {
	var r preset
	dir := p.presetsDir()
	if !profileName.MatchString(name) || !filepath.IsAbs(dir) {
		return r, errors.New("expected a preset name and absolute configuration directory")
	}
	path := filepath.Join(dir, name+".json")
	// Allow Nix out-links. Never wait on a pipe or take launch settings from
	// a file in the writable project or the instance state.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return r, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return r, errors.New("expected a regular preset file")
	}
	real, err := fdPath(f)
	if err != nil {
		return r, err
	}
	if (project != "" && (within(project, path) || within(project, real))) || within(p.state, real) {
		return r, errors.New("presets must be outside the project and Dauda state")
	}
	const limit = 64 * 1024
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return r, err
	}
	if len(data) > limit || !utf8.Valid(data) {
		return r, errors.New("expected a single JSON preset of at most 64 KiB")
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.Schema != 1 {
		return r, errors.New("expected preset schema 1")
	}
	return r, nil
}

func (p paths) applyPreset(o *options, name string) error {
	r, err := p.readPreset(name, o.project)
	if err != nil {
		return fmt.Errorf("preset %s: %w", name, err)
	}
	// Merge once at selection. The TUI launches this same value even if a
	// different preset is installed while the review screen is open.
	next := *o
	next.preset, next.resources, next.fresh = name, r, true
	next.private = next.private || r.Private
	next.noNet = next.noNet || r.NoNetwork || offline == "true"
	next.env = slices.Concat(next.env, r.Env)
	for _, key := range r.Grants {
		switch key {
		case "git":
			next.git = true
		case "gh-config":
			next.ghConfig = true
		case "gh-token":
			next.gh = true
		case "ssh-agent":
			next.ssh = true
		case "nix":
			next.nix = true
		case "display":
			next.display = true
		case "audio":
			next.audio = true
		case "gpu":
			next.gpu = true
		default:
			return fmt.Errorf("unknown preset grant %q", key)
		}
	}
	if err := next.validateAccess(); err != nil {
		return err
	}
	for i, pkg := range r.Packages {
		if !validStore.MatchString(pkg) || slices.Contains(r.Packages[:i], pkg) {
			return fmt.Errorf("invalid or duplicate package %q, expected a Nix output", pkg)
		}
		if err := checkStoreDirectory(storeRoot, pkg+"/bin"); err != nil {
			return fmt.Errorf("preset package %s/bin: %w", pkg, err)
		}
	}
	names := make(map[string]bool)
	for _, mount := range r.Shares {
		if !profileName.MatchString(mount.Name) || names[mount.Name] {
			return fmt.Errorf("invalid or duplicate share name %q", mount.Name)
		}
		names[mount.Name] = true
		if _, err := p.sharePath(mount.Path, o.project); err != nil {
			return fmt.Errorf("share %s: %w", mount.Name, err)
		}
	}
	*o = next
	return nil
}

func fdPath(f *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
}

func (p paths) sharePath(src, project string) (string, error) {
	if strings.HasPrefix(src, "~/") {
		src = p.home + src[1:]
	}
	if !filepath.IsAbs(src) || filepath.Clean(src) != src || strings.IndexFunc(src, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
		return "", errors.New("use a clean absolute path or ~/path")
	}
	// No implicit home, credentials, policy, or system tree mounts. Dedicated
	// grants manage agent state and individual host sockets.
	protected := []string{"/dev", "/proc", "/sys", "/nix", "/run", "/etc", "/usr", "/bin", "/lib", "/lib64",
		p.state, p.presetsDir(), p.home + "/.ssh", p.home + "/.claude", p.home + "/.claude.json", p.home + "/.codex",
		p.xdg("CONFIG", ".config") + "/opencode", p.xdg("DATA", ".local/share") + "/opencode", p.xdg("STATE", ".local/state") + "/opencode",
		os.Getenv("CODEX_HOME"), os.Getenv("CLAUDE_CONFIG_DIR"), project}
	if within(src, p.home) || src == "/tmp" {
		return "", errors.New("choose a specific file or directory")
	}
	for _, dir := range protected {
		if dir != "" && (within(dir, src) || within(src, dir)) {
			return "", errors.New("overlaps the project or a protected path")
		}
	}
	return src, nil
}

func (p paths) shareResources(s *sandbox, o options) error {
	for _, mount := range o.resources.Shares {
		src, err := p.sharePath(mount.Path, o.project)
		if err != nil {
			return err
		}
		// Bind the checked object itself. O_PATH avoids reading devices,
		// files or FIFOs while determining the type of the share.
		const oPath = 0x200000 // Linux O_PATH on amd64 and arm64
		f, err := os.OpenFile(src, oPath|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return fmt.Errorf("share %s: %w", mount.Name, err)
		}
		fd := s.fd(f)
		st, err := f.Stat()
		if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
			return fmt.Errorf("share %s must be a regular file or directory", mount.Name)
		}
		real, err := fdPath(f)
		if err != nil || real != src {
			return fmt.Errorf("share %s must use its real path without symlinks", mount.Name)
		}
		bind := "--ro-bind-fd"
		if mount.Writable {
			bind = "--bind-fd"
		}
		s.add(bind, fd, sharesDir+"/"+mount.Name)
	}
	return nil
}
