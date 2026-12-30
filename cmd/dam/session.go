package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

type namespaces struct {
	PID   int    `json:"child-pid"`
	Mount uint64 `json:"mnt-namespace"`
	PIDNS uint64 `json:"pid-namespace"`
}

type session struct {
	Endpoint    string     `json:"endpoint,omitempty"`
	ID          string     `json:"id"`
	Agent       string     `json:"agent"`
	Project     string     `json:"project"`
	Profile     string     `json:"profile"`
	Preset      string     `json:"preset,omitempty"`
	Packages    []string   `json:"packages,omitempty"`
	Private     bool       `json:"private"`
	ProviderEnv *bool      `json:"providerEnv,omitempty"`
	NoNetwork   bool       `json:"noNetwork"`
	HasGrants   bool       `json:"hasGrants"`
	Grants      []string   `json:"grants,omitempty"`
	Started     time.Time  `json:"startedAt,omitzero"`
	Mode        string     `json:"mode,omitempty"`
	Tmux        bool       `json:"tmux,omitempty"`
	Extra       bool       `json:"extra"`
	Artifact    artifact   `json:"artifact"`
	NS          namespaces `json:"namespace"`
	Status      string     `json:"status,omitempty"`
	Version     string     `json:"version,omitempty"`
	Release     string     `json:"release,omitempty"`
}

func (n namespaces) proc(name string) string { return fmt.Sprintf("/proc/%d/%s", n.PID, name) }
func (n namespaces) alive() bool {
	if n.PID <= 1 || n.Mount == 0 || n.PIDNS == 0 {
		return false
	}
	for name, ino := range map[string]uint64{"mnt": n.Mount, "pid": n.PIDNS} {
		got, err := os.Readlink(n.proc("ns/" + name))
		if err != nil || got != fmt.Sprintf("%s:[%d]", name, ino) {
			return false
		}
	}
	return true
}

func (p paths) sessions() ([]session, error) {
	root := filepath.Join(p.state, "instances")
	dirs, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []session{}, nil
	}
	if err != nil {
		return nil, err
	}
	live := []session{}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		data, e := os.ReadFile(filepath.Join(root, d.Name(), "session.json"))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		var info session
		if err := json.Unmarshal(data, &info); err != nil {
			return nil, err
		}
		if d.Name() != info.ID || !info.NS.alive() {
			continue
		}
		if info.Started.IsZero() {
			if st, err := d.Info(); err == nil {
				info.Started = st.ModTime()
			}
		}
		if info.Endpoint != "" {
			info.Endpoint = socketURL(info.Endpoint)
		}
		info.Status = "running"
		if info.Agent != "shell" {
			selected := p
			selected.profile = info.Profile
			pin, e := selected.pinned(info.Agent)
			info.Version = versionOf(info.Agent, info.Artifact.StorePath)
			if r := p.cached(info.Agent); r != (releases{}) && e == nil {
				info.Release = r.status(info.Agent, pin)
			}
			switch {
			case e != nil:
				info.Status = "unknown"
			case pin == info.Artifact:
				info.Status = "current"
			default:
				info.Status = "renewal available"
			}
		}
		live = append(live, info)
	}
	return live, nil
}

func (p paths) sessionCommand(verb string, args []string) error {
	live, err := p.sessions()
	if err != nil {
		return err
	}
	if verb == "list" {
		if len(args) == 1 && args[0] == "--json" {
			return json.NewEncoder(os.Stdout).Encode(live)
		}
		if len(args) != 0 {
			return errors.New("usage: dam list [--json]")
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "INSTANCE\tPROFILE\tPRESET\tRUNNING\tSTATE\tNETWORK\tSTATUS\tRELEASE\tPROJECT")
		for _, s := range live {
			state, net := "host", "shared"
			if s.Private || s.Agent == "shell" {
				state = "private"
			}
			if s.NoNetwork {
				net = "off"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%q\n", s.ID, s.Profile, s.Preset, s.Version, state, net, s.Status, s.Release, s.Project)
		}
		return w.Flush()
	}
	if len(args) < 1 || (verb != "enter" && len(args) != 1) {
		return fmt.Errorf("expected dam %s ID", verb)
	}
	for _, s := range live {
		if s.ID != args[0] {
			continue
		}
		if verb == "endpoint" {
			if s.Endpoint == "" {
				return errors.New("this instance does not expose an app-server socket")
			}
			file, err := os.Lstat(strings.TrimPrefix(s.Endpoint, "unix://"))
			if err != nil || file.Mode()&os.ModeSocket == 0 {
				return errors.New("app-server socket is not ready")
			}
			fmt.Println(s.Endpoint)
			return nil
		}
		if verb == "stop" {
			return s.stop()
		}
		args = args[1:]
		if len(args) > 0 && args[0] == "--" {
			args = args[1:]
		}
		return s.join(options{agent: s.Agent, project: s.Project, shell: true, args: args})
	}
	return fmt.Errorf("no live sandbox %q", args[0])
}

func (s session) stop() error {
	// Pin the process handle before checking its namespaces. Terminating the
	// sandbox's PID 1 also releases descendants, including joined processes.
	proc, err := os.FindProcess(s.NS.PID)
	if err != nil {
		return err
	}
	defer proc.Release()
	if !s.NS.alive() {
		return errors.New("sandbox already stopped")
	}
	return proc.Kill()
}

func (s session) shareProviderEnv() bool {
	if s.ProviderEnv == nil {
		// Registrations from before the individual provider switch.
		return !s.Private
	}
	return *s.ProviderEnv
}

func (s session) join(o options) error {
	if (offline == "true" || o.noNet) && !s.NoNetwork {
		return errors.New("cannot enter a networked sandbox with --no-network")
	}
	if o.private && !s.Private {
		return errors.New("cannot enter a sandbox with shared agent state when private state was requested")
	}
	if o.host && s.Private {
		return errors.New("cannot enter a private sandbox when shared agent state was requested")
	}
	if o.providerEnv != unset && o.shareProviderEnv() != s.shareProviderEnv() {
		return errors.New("cannot change provider environment forwarding in a live sandbox")
	}
	// Ask nsenter to join through a pidfd. Verify both namespaces inside
	// the new root before handing the environment and argv to the payload.
	if !s.NS.alive() {
		return errors.New("sandbox stopped during entry")
	}
	args := []string{"--no-new-privs", "--", nsenter, "--target", strconv.Itoa(s.NS.PID), "--user", "--mount", "--pid", "--ipc", "--uts", "--root", "--preserve-credentials", "--wdns=/"}
	if s.NoNetwork {
		args = append(args, "--net")
	}
	args = append(args, "--", tool("bash"), "--noprofile", "--norc", "-c",
		`[[ "$("$1" /proc/self/ns/mnt)" == "$2" && "$("$1" /proc/self/ns/pid)" == "$3" ]] || exit 125
   shift 3; exec "$@"`, "dam-enter", tool("readlink"), fmt.Sprintf("mnt:[%d]", s.NS.Mount), fmt.Sprintf("pid:[%d]", s.NS.PIDNS))
	args = append(args, entrypoint(o, s.Artifact)...)
	cmd := command(tool("setpriv"), args)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	defer saveTerminal()()
	return exitCode(cmd.Run())
}

// An explicit stop kills the whole PID namespace, including the PTY helper.
// In that case the helper cannot restore the calling terminal itself.
func saveTerminal() func() {
	s, err := os.Stdin.Stat()
	if err != nil || s.Mode()&os.ModeCharDevice == 0 {
		return func() {}
	}
	stty := tool("stty")
	get := exec.Command(stty, "-g")
	get.Stdin = os.Stdin
	mode, err := get.Output()
	if err != nil {
		return func() {}
	}
	return func() {
		set := exec.Command(stty, strings.TrimSpace(string(mode)))
		set.Stdin = os.Stdin
		_ = set.Run()
	}
}

func exitCode(err error) error {
	var e *exec.ExitError
	if errors.As(err, &e) {
		if s, ok := e.Sys().(syscall.WaitStatus); ok && s.Signaled() {
			return exitStatus(128 + int(s.Signal()))
		}
		return exitStatus(e.ExitCode())
	}
	return err
}

func (o options) hasGrants() bool {
	return len(o.grants()) > 0
}

// Record grant names only. Never put forwarded variables or arguments into
// the registry, even for display.
func (o options) grants() []string {
	var names []string
	for _, g := range o.grantFlags() {
		if *g.on {
			names = append(names, g.name)
		}
	}
	if len(o.env) > 0 {
		names = append(names, "env")
	}
	for _, share := range o.resources.Shares {
		names = append(names, share.label())
	}
	return names
}

func (p paths) launch(o options) error {
	if err := o.resolveAccess(accessRequest{}); err != nil {
		return err
	}
	p.profile = o.profile
	l, err := lock(filepath.Join(p.state, "locks", o.key(), p.profile))
	if err != nil {
		return err
	}
	defer l.Close()
	if !o.fresh {
		live, err := p.sessions()
		if err != nil {
			return err
		}
		for _, s := range live {
			if s.Agent != o.agent || s.Project != o.project || s.Profile != p.profile || s.Extra {
				continue
			}
			l.Close()
			if o.stop {
				return s.stop()
			}
			if !o.enter && (o.private != s.Private || o.shareProviderEnv() != s.shareProviderEnv() ||
				o.noNet != s.NoNetwork || o.hasGrants() || s.HasGrants) {
				return fmt.Errorf("%s is running, use --new to change access or --enter to join", s.ID)
			}
			fmt.Fprintln(os.Stderr, "dam: joining", s.ID)
			return s.join(o)
		}
	}
	if o.stop || o.enter {
		return fmt.Errorf("no live %s sandbox in %s", o.agent, o.project)
	}
	root := filepath.Join(p.state, "instances")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, o.agent+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	grants := o.grants()
	providerEnv := o.shareProviderEnv()
	instance := session{ID: filepath.Base(dir), Agent: o.agent, Project: o.project, Profile: p.profile,
		Preset: o.preset, Packages: o.resources.Packages, ProviderEnv: &providerEnv,
		Private: o.private, NoNetwork: o.noNet, Extra: o.fresh, HasGrants: len(grants) > 0, Grants: grants, Tmux: o.tmux, Mode: "agent"}
	switch {
	case o.server:
		instance.Mode = "server"
	case o.stdio:
		instance.Mode = "stdio"
	case o.shell:
		instance.Mode = "shell"
	}
	if o.agent != "shell" {
		instance.Artifact, err = p.selectAgent(o.agent, "realize", "", filepath.Join(dir, "package"))
		if err != nil {
			return err
		}
	}
	var sb sandbox
	defer sb.close()
	// Replacing a preset must not collect a running instance's tools.
	for i, pkg := range instance.Packages {
		if err := addRoot(filepath.Join(dir, "tool-"+strconv.Itoa(i)), pkg); err != nil {
			return fmt.Errorf("retain preset package: %w", err)
		}
	}
	if err = p.sandbox(&sb, o, instance.ID, instance.Artifact); err != nil {
		return err
	}
	if o.server {
		rpc, err := os.MkdirTemp("/tmp", "dauda-rpc-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(rpc)
		sb.add("--bind", rpc, rpcDir, "--bind", rpc, codexSocketDir())
		instance.Endpoint = "unix://" + rpc + "/rpc.sock"
		fmt.Fprintf(os.Stderr, "dam: %s, connect from another terminal\n  command codex --remote \"$(dam endpoint %s)\"\n", instance.ID, instance.ID)
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return err
	}
	defer rd.Close()
	sb.add("--info-fd", sb.fd(wr), "--")
	sb.add(entrypoint(o, instance.Artifact)...)
	child := command(bwrap, sb.flags)
	child.ExtraFiles = sb.files
	defer saveTerminal()()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)
	if err = child.Start(); err != nil {
		return err
	}
	sb.close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-signals:
			child.Process.Kill()
		case <-done:
		}
	}()
	err = json.NewDecoder(rd).Decode(&instance.NS)
	if err == nil && instance.NS.alive() {
		instance.Started = time.Now().UTC()
		if err = writeJSON(filepath.Join(dir, "session.json"), instance); err != nil {
			child.Process.Kill()
			child.Wait()
			return err
		}
	}
	l.Close()
	return exitCode(child.Wait())
}

// Keep the socket mount separate from any /run/dauda/shares entries.
const rpcDir = "/run/dauda/rpc"

func codexSocketDir() string {
	return "/tmp/codex-daemon-" + strconv.Itoa(os.Getuid())
}

// Linux Codex can put a symlink at the requested path, pointing at a
// protected socket in its own private /tmp. Both guest directories are
// backed by one empty per-instance directory. Never follow guest symlinks
// in the host filesystem.
func socketURL(url string) string {
	path := strings.TrimPrefix(url, "unix://")
	if target, err := os.Readlink(path); err == nil {
		if filepath.Dir(target) != codexSocketDir() || filepath.Base(target) == ".." {
			return ""
		}
		path = filepath.Join(filepath.Dir(path), filepath.Base(target))
	}
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return ""
	}
	return "unix://" + path
}

func (p paths) doctor(args []string) error {
	if len(args) == 2 && args[0] == "--profile" && profileName.MatchString(args[1]) {
		p.profile = args[1]
	} else if len(args) != 0 {
		return errors.New("usage: dam doctor [--profile NAME]")
	}
	fmt.Println("Dauda state:", p.state)
	for _, agent := range agentNames {
		a, err := p.pinned(agent)
		if err != nil {
			fmt.Printf("%s: %s\n", agent, "unselected")
			continue
		}
		fmt.Printf("%s: %s\n", agent, a.StorePath)
	}
	if !strings.HasPrefix(bwrap, "/") {
		return errors.New("use the Nix build of dam")
	}
	cmd := command(bwrap, []string{"--unshare-user", "--unshare-net", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--new-session", "--die-with-parent", "--ro-bind", "/nix/store", "/nix/store", "--proc", "/proc", "--dev", "/dev", "--", tool("true")})
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Bubblewrap namespace check failed: %w", err)
	}
	fmt.Println("Bubblewrap namespaces: OK")
	return nil
}
