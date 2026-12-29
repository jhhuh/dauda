// Command dam runs a single coding agent in a project-scoped Bubblewrap sandbox.
package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Nix supplies absolute executable paths. Do not search the host PATH.
var bwrap, tools, caBundle, nsenter, nixBin, nixSystem, offline string
var nixLD, loader, ldLibraries string

const usage = `Dauda — Linux sandboxes for coding agents

  dam <claude|opencode|opencode2|codex|shell> [options] [project] [-- args...]
  dam ui [--profile NAME] [project] Live dashboard (also: dam dashboard)
  dam aliases [bash|zsh|fish|sh] [options] [AGENT...]
                                    Print shell aliases (see dam aliases --help)
  dam presets [NAME]                List user presets or print a validated preset
  dam list [--json]                 Show live sandboxes and pin changes
  dam enter ID [-- bash-args...]    Open a shell in an existing sandbox
  dam endpoint ID                   Print the Codex Unix socket URL
  dam stop ID                       Stop that sandbox and its child processes
  dam realize AGENT [--json] [--out-link PATH]
  dam update AGENT [--rev COMMIT | --from INSTALLABLE]
  dam rollback AGENT                Switch back to the previous package
  dam watch [AGENT] [--once] [--json] [--profile NAME] [--interval 30m]
                                    Compare publisher, Numtide and local pins
  dam watch AGENT --profile NAME --auto-upgrade
                                    Update future launches, leave live sessions alone
  dam doctor                        Check Bubblewrap and show local pins

Options go before the project (default "."). Use -- before agent flags.
  --profile NAME  Select an independent set of agent pins (default "default")
  --preset NAME   Start a new instance with a named set of resources
  --private       Use isolated, persistent project state instead of host login
  --host-state    Share selected agent config, history and credentials (default)
  --no-network    Give the sandbox a separate network namespace
  --nix           Connect the host Nix daemon (powerful, requires network mode)
  --git           Read host Git config (no SSH keys)
  --ssh-agent     Forward your SSH agent socket and known hosts
  --gh-token      Forward GH_TOKEN and GITHUB_TOKEN
  --gh-config     Read host gh config
  --env NAME      Pass a specific exported variable (repeatable)
  --display       Share local Wayland/X11 display (trusted projects only)
  --audio         Share local PipeWire and PulseAudio sockets
  --gpu           Share GPU devices under /dev/dri
  --stdio         Run Codex app-server on standard input and output
  --server        Run Codex app-server on a dedicated Unix socket
  --tmux          Start the agent under tmux
  --shell         Run bash with this agent on PATH instead
  --new           Create an additional isolated instance
  --enter         Enter the primary instance as a shell
  --stop          Stop the primary instance

The project and selected agent state are writable. Networking is shared by
default. Use --private to keep your existing agent login out of the sandbox.
`

type options struct {
	stdio, server, audio, gpu                      bool
	agent, project, profile                        string
	preset                                         string
	resources                                      preset
	args                                           []string
	private, host, shell, tmux, enter, stop, fresh bool
	noNet, nix, git, gh, ghConfig, ssh, display    bool
	env                                            []string
}

func parseLaunch(agent string, args []string) (options, error) {
	o := options{agent: agent, shell: agent == "shell"}
	fs := flag.NewFlagSet("dam "+agent, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	showVersion := fs.Bool("version", false, "")
	fs.StringVar(&o.profile, "profile", "default", "")
	fs.Func("preset", "", func(name string) error {
		if !profileName.MatchString(name) || o.preset != "" {
			return errors.New("expected one preset name")
		}
		o.preset = name
		return nil
	})
	for name, v := range map[string]*bool{
		"private": &o.private, "host-state": &o.host, "shell": &o.shell, "tmux": &o.tmux,
		"enter": &o.enter, "stop": &o.stop, "new": &o.fresh, "no-network": &o.noNet,
		"nix": &o.nix, "git": &o.git, "gh-token": &o.gh, "gh-config": &o.ghConfig,
		"server": &o.server, "stdio": &o.stdio, "ssh-agent": &o.ssh, "display": &o.display, "audio": &o.audio, "gpu": &o.gpu,
	} {
		fs.BoolVar(v, name, *v, "")
	}
	fs.Func("env", "", func(k string) error {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return fmt.Errorf("expected an environment variable name")
		}
		o.env = append(o.env, k)
		return nil
	})
	before, after := args, []string(nil)
	for i, arg := range args {
		if arg == "--" {
			before, after = args[:i], args[i+1:]
			break
		}
	}
	if err := fs.Parse(before); err != nil {
		return o, err
	}
	if !profileName.MatchString(o.profile) {
		return o, errors.New("invalid profile name")
	}
	o.project = "."
	if fs.NArg() > 0 {
		o.project = fs.Arg(0)
		o.args = append(o.args, fs.Args()[1:]...)
		if fs.NArg() > 1 && len(before) < len(args) {
			o.args = append(o.args, "--")
		}
	}
	o.args = append(o.args, after...)
	if *showVersion {
		o.args = append([]string{"--version"}, o.args...)
	}
	o.noNet = o.noNet || offline == "true"
	if o.server || o.stdio {
		if agent != "codex" || o.server && o.stdio || o.shell || o.tmux || o.stop || o.enter || len(o.args) != 0 {
			return o, errors.New("--server and --stdio each require a standalone codex launch without extra arguments")
		}
		o.fresh = true
		url := "stdio://"
		if o.server {
			url = "unix://" + rpcDir + "/rpc.sock"
		}
		o.args = []string{"app-server", "--listen", url}
	}
	if o.preset != "" {
		o.fresh = true
	}
	if o.enter && o.stop || o.fresh && (o.enter || o.stop) || o.stop && (o.tmux || len(o.args) > 0) {
		return o, errors.New("incompatible session options")
	}
	if o.enter {
		o.shell = true
	}
	return o, o.validateAccess()
}

func (o options) validateAccess() error {
	if o.private && o.host {
		return errors.New("choose either --private or --host-state")
	}
	if o.noNet && (o.nix || o.ssh || o.display || o.audio) {
		return errors.New("--no-network cannot forward host sockets through --nix, --ssh-agent, --display or --audio")
	}
	for _, k := range o.env {
		if !envName.MatchString(k) || reserved(k) {
			return errors.New("invalid or reserved environment variable name")
		}
	}
	return nil
}

type paths struct{ home, state, profile string }

func userPaths() (paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return paths{}, err
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return paths{}, errors.New("HOME must be an absolute home directory")
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return paths{}, err
	}
	if home == "/" {
		return paths{}, errors.New("HOME resolves to the filesystem root")
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local/state")
	}
	if !filepath.IsAbs(state) {
		return paths{}, errors.New("XDG_STATE_HOME must be absolute")
	}
	root := filepath.Join(state, "dauda")
	if err := os.MkdirAll(root, 0700); err != nil {
		return paths{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return paths{}, err
	}
	if within(root, home) {
		return paths{}, errors.New("invalid Dauda state directory")
	}
	return paths{home, root, "default"}, nil
}

func within(parent, path string) bool {
	return parent == path || strings.HasPrefix(path, strings.TrimSuffix(parent, "/")+"/")
}

func (p paths) canonical(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty project path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%q is not a directory", dir)
	}
	for _, root := range []string{"/dev", "/proc", "/sys", "/nix", "/run", "/etc", "/bin", "/usr", "/lib", "/lib64", p.state} {
		if within(root, dir) || within(dir, root) {
			return "", fmt.Errorf("project overlaps protected path %q", root)
		}
	}
	if within(dir, p.home) || dir == "/tmp" {
		return "", errors.New("choose a specific project directory, not an entire home or /tmp")
	}
	for _, sub := range []string{".codex", ".claude", ".config/opencode", ".local/share/opencode", ".local/state/opencode", ".ssh"} {
		protected := filepath.Join(p.home, sub)
		if within(dir, protected) || within(protected, dir) {
			return "", fmt.Errorf("project overlaps protected path %q", protected)
		}
	}
	return dir, nil
}

func (o options) key() string {
	sum := sha256.Sum256([]byte(o.project))
	return fmt.Sprintf("%s-%x", o.agent, sum[:8])
}

func run(args []string) error {
	if name, ok := strings.CutSuffix(filepath.Base(os.Args[0]), "-sandbox"); ok {
		args = append([]string{name}, args...)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Println("dam 0.1.0")
		return nil
	}
	if args[0] == "aliases" {
		return emitAliases(args[1:], os.Stdout)
	}
	p, err := userPaths()
	if err != nil {
		return err
	}
	verb, args := args[0], args[1:]
	switch verb {
	case "ui", "dashboard", "tui":
		return p.dashboard(args)
	case "watch":
		return p.watch(args)
	case "presets":
		return p.presets(args)
	case "realize", "update", "rollback":
		return p.packageCommand(verb, args)
	case "doctor":
		return p.doctor(args)
	case "list", "enter", "stop", "endpoint":
		return p.sessionCommand(verb, args)
	}
	if _, ok := agents[verb]; !ok && verb != "shell" {
		return fmt.Errorf("unknown command %q (see dam help)", verb)
	}
	o, err := parseLaunch(verb, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage)
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w (use -- before agent arguments)", err)
	}
	o.project, err = p.canonical(o.project)
	if err != nil {
		return err
	}
	if o.preset != "" {
		if err := p.applyPreset(&o, o.preset); err != nil {
			return err
		}
	}
	return p.launch(o)
}

type exitStatus int

func (s exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(s)) }

func main() {
	if err := run(os.Args[1:]); err != nil {
		if code, ok := err.(exitStatus); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "dam:", err)
		os.Exit(1)
	}
}
