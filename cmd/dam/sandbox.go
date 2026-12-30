package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type sandbox struct {
	flags []string
	files []*os.File
	env   map[string]string
}

func (s *sandbox) add(args ...string) { s.flags = append(s.flags, args...) }
func (s *sandbox) close() {
	for _, f := range s.files {
		f.Close()
	}
}
func (s *sandbox) fd(f *os.File) string {
	s.files = append(s.files, f)
	return strconv.Itoa(2 + len(s.files))
}

func tool(name string) string {
	for _, dir := range filepath.SplitList(tools) {
		path := filepath.Join(dir, name)
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0111 != 0 {
			return path
		}
	}
	return ""
}

func (s *sandbox) share(src, dst string) error {
	if !filepath.IsAbs(src) {
		return fmt.Errorf("expected an absolute path for %q", src)
	}
	if err := os.MkdirAll(src, 0700); err != nil {
		return err
	}
	s.add("--bind", src, dst)
	return nil
}

func (p paths) xdg(key, fallback string) string {
	if v := os.Getenv("XDG_" + key + "_HOME"); v != "" {
		return v
	}
	return filepath.Join(p.home, fallback)
}

func (p paths) projectState(o options) string {
	mode := "host"
	if o.private || o.agent == "shell" {
		mode = "private"
	}
	root := filepath.Join(p.state, "projects", o.key(), o.profile)
	if o.preset != "" {
		root = filepath.Join(root, "presets", o.preset)
	}
	return filepath.Join(root, mode)
}

func (o options) shareProviderEnv() bool {
	return o.providerEnv == on || (o.providerEnv == unset && !o.private)
}

func (p paths) stateMounts(s *sandbox, o options) error {
	home := p.home
	root := p.projectState(o)
	// Never expose the host-side pin files, registry or tmux sockets. Only
	// mount individual state subtrees, each at its usual in-sandbox location.
	for _, sub := range []string{".local/bin", ".local/lib", ".cache"} {
		if err := s.share(filepath.Join(root, sub), filepath.Join(home, sub)); err != nil {
			return err
		}
	}
	if o.agent != "opencode" && o.agent != "opencode2" {
		if err := s.share(filepath.Join(root, ".local/share"), filepath.Join(home, ".local/share")); err != nil {
			return err
		}
	}
	mount := func(sub, src string) error {
		if o.private {
			src = filepath.Join(root, sub)
		} else {
			if !filepath.IsAbs(src) {
				return fmt.Errorf("agent state path must be absolute: %q", src)
			}
			if err := os.MkdirAll(src, 0700); err != nil {
				return err
			}
			real, err := filepath.EvalSymlinks(src)
			if err != nil {
				return err
			}
			if within(real, p.home) || within(real, p.state) || within(p.state, real) {
				return fmt.Errorf("refusing broad or overlapping agent state path %q", real)
			}
			src = real
		}
		if within(o.project, filepath.Clean(src)) || within(filepath.Clean(src), o.project) {
			return fmt.Errorf("agent state overlaps project %q", o.project)
		}
		return s.share(src, filepath.Join(home, sub))
	}
	switch o.agent {
	case "claude":
		dir := os.Getenv("CLAUDE_CONFIG_DIR")
		if dir == "" {
			dir = filepath.Join(home, ".claude")
		}
		if err := mount(".claude", dir); err != nil {
			return err
		}
		// With an explicit config directory Claude stores .claude.json inside
		// it. Keep private account/onboarding data across launches and avoid
		// seeding a custom account with the default account's metadata.
		if o.private || os.Getenv("CLAUDE_CONFIG_DIR") != "" {
			s.env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, ".claude")
		} else {
			// Host Claude can atomically replace this file at any time.
			// Pin a snapshot and let the guest replace its own copy freely.
			f, err := os.Open(filepath.Join(home, ".claude.json"))
			if err == nil {
				s.add("--perms", "0600", "--file", s.fd(f), filepath.Join(home, ".claude.json"))
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		s.env["CLAUDE_SANDBOX"] = "1"
		s.env["CLAUDE_SANDBOX_BACKEND"] = "bubblewrap"
		// Numtide defaults to forced plugin refreshes even when CLI
		// background updates are disabled. Leave shared plugins alone.
		s.env["DISABLE_AUTOUPDATER"] = "1"
		s.env["DISABLE_UPDATES"] = "1"
		s.env["FORCE_AUTOUPDATE_PLUGINS"] = "0"
	case "codex":
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".codex")
		}
		if err := mount(".codex", dir); err != nil {
			return err
		}
		s.env["CODEX_HOME"] = filepath.Join(home, ".codex")
	case "opencode", "opencode2":
		s.env["OPENCODE_DISABLE_AUTOUPDATE"] = "true"
		for _, x := range []struct{ k, sub string }{{"CONFIG", ".config"}, {"DATA", ".local/share"}, {"STATE", ".local/state"}} {
			if err := mount(x.sub+"/opencode", filepath.Join(p.xdg(x.k, x.sub), "opencode")); err != nil {
				return err
			}
		}
	}
	if o.shareProviderEnv() {
		for _, name := range agents[o.agent].env {
			s.forward(name)
		}
	}
	return nil
}

func (s *sandbox) forward(name string) {
	if val, ok := os.LookupEnv(name); ok {
		s.env[name] = val
	}
}

func socket(path string) bool {
	fi, err := os.Stat(path)
	return filepath.IsAbs(path) && err == nil && fi.Mode()&os.ModeSocket != 0
}

var localDisplay = regexp.MustCompile("^:([0-9]+)([.][0-9]+)?$")

const nixSocket = "/nix/var/nix/daemon-socket/socket"

// Use the same probes for optional workstation resources and explicit grants.
func displaySockets() (wayland, x11 string) {
	if disp := os.Getenv("WAYLAND_DISPLAY"); disp != "" {
		src := disp
		if !filepath.IsAbs(src) {
			src = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), disp)
		}
		if socket(src) {
			wayland = src
		}
	}
	if match := localDisplay.FindStringSubmatch(os.Getenv("DISPLAY")); match != nil {
		sock := "/tmp/.X11-unix/X" + match[1]
		if socket(sock) {
			x11 = sock
		}
	}
	return wayland, x11
}

func audioSockets() []string {
	var sockets []string
	for _, suffix := range []string{"pipewire-0", "pulse/native"} {
		if socket(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), suffix)) {
			sockets = append(sockets, suffix)
		}
	}
	return sockets
}

func (p paths) display(s *sandbox) error {
	wayland, x11 := displaySockets()
	if wayland == "" && x11 == "" {
		return errors.New("--display needs a local Wayland or X11 display socket")
	}
	if wayland != "" {
		s.add("--ro-bind", wayland, s.env["XDG_RUNTIME_DIR"]+"/wayland-0")
		s.env["WAYLAND_DISPLAY"] = "wayland-0"
	}
	if x11 != "" {
		s.add("--ro-bind", x11, x11)
		s.forward("DISPLAY")
		auth := os.Getenv("XAUTHORITY")
		if auth == "" {
			auth = filepath.Join(p.home, ".Xauthority")
		}
		if filepath.IsAbs(auth) {
			s.add("--ro-bind-try", auth, "/run/dauda-xauthority")
			s.env["XAUTHORITY"] = "/run/dauda-xauthority"
		}
	}
	return nil
}

func (p paths) grants(s *sandbox, o options) error {
	if o.nix {
		if !socket(nixSocket) {
			return errors.New("Nix daemon socket is unavailable")
		}
		s.add("--bind", nixSocket, nixSocket)
		s.env["NIX_REMOTE"] = "daemon"
		s.env["NIX_CONFIG"] = "experimental-features = nix-command flakes"
	}
	if o.git {
		s.add("--ro-bind-try", p.home+"/.gitconfig", p.home+"/.gitconfig",
			"--ro-bind-try", filepath.Join(p.xdg("CONFIG", ".config"), "git"), p.home+"/.config/git")
	}
	if o.ssh {
		sock := os.Getenv("SSH_AUTH_SOCK")
		if !socket(sock) {
			return errors.New("SSH_AUTH_SOCK is unavailable")
		}
		s.add("--ro-bind", sock, "/run/dauda-ssh",
			"--ro-bind-try", p.home+"/.ssh/known_hosts", p.home+"/.ssh/known_hosts")
		s.env["SSH_AUTH_SOCK"] = "/run/dauda-ssh"
	}
	if o.gh {
		s.forward("GH_TOKEN")
		s.forward("GITHUB_TOKEN")
	}
	if o.ghConfig {
		s.add("--ro-bind-try", filepath.Join(p.xdg("CONFIG", ".config"), "gh"), p.home+"/.config/gh")
	}
	if o.gpu {
		if _, err := os.Stat("/dev/dri"); err != nil {
			return fmt.Errorf("GPU: %w", err)
		}
		s.add("--dev-bind", "/dev/dri", "/dev/dri", "--ro-bind-try", "/run/opengl-driver", "/run/opengl-driver")
	}
	if o.audio {
		sockets := audioSockets()
		if len(sockets) == 0 {
			return errors.New("--audio needs PipeWire or PulseAudio in XDG_RUNTIME_DIR")
		}
		for _, suffix := range sockets {
			path := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), suffix)
			s.add("--ro-bind", path, filepath.Join(s.env["XDG_RUNTIME_DIR"], suffix))
		}
	}
	if o.display {
		if err := p.display(s); err != nil {
			return err
		}
	}
	for _, key := range o.env {
		if !envName.MatchString(key) || reserved(key) {
			return fmt.Errorf("cannot override sandbox variable %q", key)
		}
		v, ok := os.LookupEnv(key)
		if !ok {
			return fmt.Errorf("%s is not exported", key)
		}
		s.env[key] = v
	}
	return nil
}

var envName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func reserved(k string) bool {
	switch k {
	case "HOME", "PATH", "SHELL", "PWD", "OLDPWD", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "BASH_ENV", "ENV", "IFS", "SHELLOPTS", "BASHOPTS":
		return true
	}
	for _, prefix := range []string{"XDG_", "DAM_", "NIX_", "LD_"} {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// Keep credentials off the command line and out of the host-side session
// record. A joining process can obtain the same environment inside the root.
func (s *sandbox) environment() error {
	f, err := os.CreateTemp("", ".dam-env-")
	if err != nil {
		return err
	}
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return err
	}
	s.add("--perms", "0400", "--ro-bind-data", s.fd(f), "/run/dam.env")
	for k, v := range s.env {
		if _, err = f.WriteString(k + "=" + v + "\x00"); err != nil {
			return err
		}
	}
	_, err = f.Seek(0, 0)
	return err
}

func (p paths) sandbox(s *sandbox, o options, id string, a artifact) error {
	if tools == "" || bwrap == "" {
		return errors.New("missing Nix runtime paths, build dam with the flake")
	}
	path := tools + ":" + p.home + "/.local/bin"
	for i := len(o.resources.Packages) - 1; i >= 0; i-- {
		path = o.resources.Packages[i] + "/bin:" + path
	}
	if a.StorePath != "" {
		path = a.StorePath + "/bin:" + path
	}
	runtime := "/run/user/" + strconv.Itoa(os.Getuid())
	home := p.home
	s.env = map[string]string{
		"DAM_PROFILE": o.profile,
		"HOME":        home, "PATH": path, "SHELL": "/bin/bash", "TERM": "xterm-256color", "LANG": "C.UTF-8",
		"SSL_CERT_FILE": caBundle, "NIX_SSL_CERT_FILE": caBundle, "TMPDIR": "/tmp",
		"XDG_RUNTIME_DIR": runtime, "XDG_CONFIG_HOME": home + "/.config", "XDG_DATA_HOME": home + "/.local/share",
		"XDG_STATE_HOME": home + "/.local/state", "XDG_CACHE_HOME": home + "/.cache",
		"DAM_AGENT": o.agent, "DAM_INSTANCE": id, "DAM_PROJECT": o.project, "DAM_SANDBOX": "bubblewrap",
	}
	if o.preset != "" {
		s.env["DAM_PRESET"] = o.preset
		s.env["DAM_SHARES"] = sharesDir
	}
	for _, k := range []string{"TERM", "COLORTERM", "NO_COLOR", "USER", "LOGNAME", "TZ"} {
		s.forward(k)
	}
	s.add("--die-with-parent", "--new-session", "--unshare-user", "--unshare-pid", "--unshare-ipc",
		"--unshare-uts", "--unshare-cgroup-try", "--hostname", "dauda", "--cap-drop", "ALL", "--clearenv")
	if o.noNet {
		s.add("--unshare-net")
	}
	s.add("--ro-bind", "/nix/store", "/nix/store", "--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/tmp", "--tmpfs", "/run", "--perms", "0700", "--dir", runtime,
		"--dir", home, "--dir", home+"/.config", "--dir", home+"/.local/share", "--dir", home+"/.local/state")
	for _, name := range []string{"resolv.conf", "hosts", "nsswitch.conf", "passwd", "group", "ssl/certs", "localtime", "protocols", "services"} {
		s.add("--ro-bind-try", "/etc/"+name, "/etc/"+name)
	}
	s.add("--symlink", tool("bash"), "/bin/bash", "--symlink", "/bin/bash", "/bin/sh",
		"--symlink", "/bin/bash", "/usr/bin/bash", "--symlink", tool("env"), "/usr/bin/env")
	if nixLD != "" {
		s.env["NIX_LD"] = loader
		s.env["NIX_LD_LIBRARY_PATH"] = ldLibraries
		for _, lib := range []string{"/lib", "/lib64"} {
			s.add("--symlink", nixLD, filepath.Join(lib, filepath.Base(loader)))
		}
	}
	if tool("chromium") != "" {
		profile := filepath.Join(p.projectState(o), "chromium")
		s.env["CHROMIUM_USER_DATA_DIR"] = profile
		if err := s.share(profile, profile); err != nil {
			return err
		}
		s.add("--ro-bind-try", "/etc/fonts", "/etc/fonts")
	}
	if err := p.stateMounts(s, o); err != nil {
		return err
	}
	if err := p.grants(s, o); err != nil {
		return err
	}
	if err := p.shareResources(s, o); err != nil {
		return err
	}
	if err := s.environment(); err != nil {
		return err
	}
	s.add("--bind", o.project, o.project, "--chdir", o.project)
	return nil
}

func entrypoint(o options, a artifact) []string {
	cmd := "/bin/bash"
	if !o.shell {
		cmd = filepath.Join(a.StorePath, a.Executable)
	}
	args := append([]string{cmd}, o.args...)
	if !o.shell && (o.agent == "opencode" || o.agent == "opencode2") && openCode2.MatchString(filepath.Base(a.StorePath)) {
		args = standalone(args)
	}
	if o.tmux {
		// tmux accepts a literal argv when it has more than one element.
		args = append([]string{tool("tmux"), "-L", "dam", "new-session", "-A", "-s", "dam", "--", tool("env"), "--"}, args...)
	}
	// --new-session disconnects the host controlling terminal. For
	// interactive launches give the program a separate controlling PTY
	// for job control and /dev/tty. Leave redirected streams byte-for-byte.
	if !o.stdio && !o.server {
		args = append([]string{"/bin/bash", "--noprofile", "--norc", "-c",
			`pty=$1; shift
 if [[ -t 0 && -t 1 && -t 2 ]]; then
   # script joins argv with spaces even after --. Send the original
   # arguments as NUL-delimited data and give its shell only fixed code.
   exec 9< <(printf '%s\0' "$@")
   exec "$pty" -qe -c 'mapfile -d "" -t argv <&9 || exit 1; exec 9<&-; exec "${argv[@]}"' /dev/null
 fi
 exec "$@"`,
			"dam-tty", tool("script")}, args...)
	}
	return append([]string{"/bin/bash", "--noprofile", "--norc", "-c",
		`set -e; while IFS= read -r -d "" item; do export "$item"; done < /run/dam.env; unset item; cd -- "$DAM_PROJECT"; exec "$@"`,
		"dam"}, args...)
}

func command(exe string, args []string) *exec.Cmd {
	cmd := exec.Command(exe, args...)
	cmd.Env = []string{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// A shared background server could execute work with an earlier process's
// package or permissions. Keep interactive OpenCode 2 in this namespace.
var openCode2 = regexp.MustCompile("^[a-z0-9]{32}-opencode2?-2[.]")

func standalone(argv []string) []string {
	insert := 1
	for _, arg := range argv[1:] {
		if arg == "--server" || arg == "--standalone" || strings.HasPrefix(arg, "--server=") || strings.HasPrefix(arg, "--standalone=") {
			return argv
		}
	}
	if len(argv) > 1 {
		switch argv[1] {
		case "--version", "-v", "--help", "-h":
			return argv
		case "run", "mini", "models", "stats", "session", "auth", "api", "reload", "machine":
			insert++
		default:
			if !strings.HasPrefix(argv[1], "-") && !strings.Contains(argv[1], "/") && argv[1] != "." && argv[1] != ".." {
				return argv
			}
		}
	}
	out := append([]string{}, argv[:insert]...)
	out = append(out, "--standalone")
	return append(out, argv[insert:]...)
}
