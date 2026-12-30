package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

const dashboardHelp = `Usage: dam ui [--profile NAME] [--once] [--watch] [project]

Browse live sandboxes and agent pins. The launch directory defaults to
the current directory. Use dam dashboard or dam tui for the same view.

  --profile NAME    Start on one profile (default: all profiles)
  --once            Print a plain snapshot and exit (automatic in a pipe)
  --watch           Check releases now and every 30 minutes while open

Local state refreshes every second. Press r for a release check. Opening
the dashboard alone never checks the network or changes a package.
Tab switches tables. Arrows or j/k move. Enter opens an instance shell or
a launch form. Press v to visit instances of a package, n for a new one,
c in the launch form to review presets, ? for all actions and q to quit.
`

type uiPin struct {
	agent, profile    string
	current, previous artifact
	generations
	releases
	problem string
	live    int
}

func (pin uiPin) status() string {
	switch {
	case pin.problem != "":
		return "pin error"
	case pin.releases == (releases{}):
		if pin.Current == "" {
			return "unselected"
		}
		return "not checked"
	default:
		return pin.releases.status(pin.agent, pin.current)
	}
}

func (pin uiPin) candidate() release {
	n := pin.Numtide
	if !n.stale() && validRev.MatchString(n.Rev) && n.Version != "" && versionOf(pin.agent, n.Path) == n.Version {
		return n
	}
	return release{}
}

func (p paths) uiPin(agent string, r releases) uiPin {
	pin := uiPin{agent: agent, profile: p.profile, releases: r}
	dir := p.pinDir(agent)
	g, err := readGenerations(dir)
	pin.generations = g
	if err == nil && g.Current != "" {
		pin.current, err = readArtifact(filepath.Join(dir, g.Current, "package"), agent)
	}
	if err != nil {
		pin.problem = err.Error()
	}
	if g.Previous != "" {
		pin.previous, _ = readArtifact(filepath.Join(dir, g.Previous, "package"), agent)
	}
	return pin
}

type dashboard struct {
	root                   paths
	profile, project       string
	profiles               []string
	live                   []session
	pins                   []uiPin
	selSession, selPin     int
	onPins                 bool
	watch                  bool
	message, problem, busy string
	// Keep a snapshot of the item the user actually saw. A refresh must
	// never redirect a confirmation to the next item in a table.
	dialog        string
	scroll        int
	target        session
	pin           uiPin
	launch        options
	presets       []string
	presetIndex   int
	review        options
	reviewProblem string
	reviewReady   bool
}

func (p paths) dashboard(args []string) error {
	d := dashboard{root: p}
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	once := fs.Bool("once", false, "")
	fs.BoolVar(&d.watch, "watch", false, "")
	fs.StringVar(&d.profile, "profile", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(dashboardHelp)
			return nil
		}
		return err
	}
	if fs.NArg() > 1 || (*once && d.watch) {
		return errors.New("use dam ui [--profile NAME] [--once | --watch] [project]")
	}
	if d.profile != "" && !profileName.MatchString(d.profile) {
		return errors.New("invalid profile name")
	}
	project := "."
	if fs.NArg() == 1 {
		project = fs.Arg(0)
	}
	dir, err := filepath.Abs(project)
	if err != nil {
		return err
	}
	d.project = dir
	d.reload()
	if *once || !interactiveTerminal() {
		if d.watch {
			return errors.New("--watch requires a terminal (use dam watch --once for a release check)")
		}
		return d.snapshot(os.Stdout)
	}
	return d.run()
}

// Reload the local registry and pin files only. This path performs no Nix
// operations, takes no profile locks and never starts a network request.
func (d *dashboard) reload() {
	var id, profile, agent string
	if len(d.live) > 0 {
		id = d.live[d.selSession].ID
	}
	if len(d.pins) > 0 {
		pin := d.pins[d.selPin]
		profile, agent = pin.profile, pin.agent
	}
	live, err := d.root.sessions()
	d.problem = ""
	if err != nil {
		d.problem = err.Error()
	}
	names := map[string]bool{"default": true}
	if d.profile != "" {
		names[d.profile] = true
	}
	dirs, err := os.ReadDir(filepath.Join(d.root.state, "profiles"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.problem = err.Error()
	}
	for _, dir := range dirs {
		if dir.IsDir() && profileName.MatchString(dir.Name()) {
			names[dir.Name()] = true
		}
	}
	d.live = nil
	counts := map[[2]string]int{}
	for _, s := range live {
		if !profileName.MatchString(s.Profile) {
			continue
		}
		names[s.Profile] = true
		if d.profile == "" || d.profile == s.Profile {
			d.live = append(d.live, s)
			counts[[2]string{s.Profile, s.Agent}]++
		}
	}
	slices.SortStableFunc(d.live, func(a, b session) int { return b.Started.Compare(a.Started) })
	d.profiles = []string{"default"}
	for name := range names {
		if name != "default" {
			d.profiles = append(d.profiles, name)
		}
	}
	slices.Sort(d.profiles[1:])
	d.pins = nil
	cached := map[string]releases{}
	for _, name := range agentNames {
		cached[name] = d.root.cached(name)
	}
	for _, name := range d.profiles {
		if d.profile != "" && name != d.profile {
			continue
		}
		p := d.root
		p.profile = name
		for _, a := range agentNames {
			pin := p.uiPin(a, cached[a])
			pin.live = counts[[2]string{name, a}]
			d.pins = append(d.pins, pin)
		}
	}
	d.selPin = min(d.selPin, len(d.pins)-1)
	d.selSession = max(0, min(d.selSession, len(d.live)-1))
	for i, s := range d.live {
		if s.ID == id {
			d.selSession = i
		}
	}
	for i, p := range d.pins {
		if p.profile == profile && p.agent == agent {
			d.selPin = i
		}
	}
	if len(d.live) == 0 {
		d.onPins = true
	}
}

func (d *dashboard) cycleProfile() {
	next := slices.Index(d.profiles, d.profile) + 1
	d.profile = ""
	if next < len(d.profiles) {
		d.profile = d.profiles[next]
	}
	d.selPin, d.selSession = 0, 0
	d.reload()
}

func (d *dashboard) move(key string) {
	idx, n := &d.selSession, len(d.live)
	if d.onPins {
		idx, n = &d.selPin, len(d.pins)
	}
	switch key {
	case "j", "down":
		*idx++
	case "k", "up":
		*idx--
	case "home", "g":
		*idx = 0
	case "end", "G":
		*idx = n - 1
	case "page-down":
		*idx += 5
	case "page-up":
		*idx -= 5
	}
	*idx = max(0, min(*idx, n-1))
}

type uiAction struct {
	quit       bool
	foreground func() error
	label      string
	work       func(context.Context) (string, error)
}

func (p paths) refreshAction() uiAction {
	return uiAction{label: "Checking publisher and Numtide releases", work: func(ctx context.Context) (string, error) {
		fresh := fetchReleases(ctx, agentNames)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		stale := 0
		for i, agent := range agentNames {
			r, err := p.cacheReleases(agent, fresh[i])
			if err != nil {
				return "", err
			}
			if r.Numtide.stale() || r.Official.stale() {
				stale++
			}
		}
		if stale != 0 {
			return fmt.Sprintf("Stale release checks %d/%d. Press i for details.", stale, len(agentNames)), nil
		}
		return "Checked all agents. Pins unchanged.", nil
	}}
}

func (d *dashboard) confirm() uiAction {
	method := d.dialog
	d.dialog = ""
	if method == "stop" {
		if err := d.target.stop(); err != nil {
			d.message = err.Error()
		} else {
			d.message = "Stopped " + d.target.ID
		}
		return uiAction{}
	}
	pin, p := d.pin, d.root
	p.profile = pin.profile
	req := pinRequest{method: method, expected: &pin.generations}
	if n := pin.candidate(); method == "update" && n.Rev != "" {
		req.source = "github:numtide/llm-agents.nix/" + n.Rev + "#" + agents[pin.agent].attr
		req.expectedOutput = n.Path
	}
	name := pin.agent + " / " + pin.profile
	return uiAction{label: "Changing pin for " + name, work: func(ctx context.Context) (string, error) {
		a, err := p.selectPackage(ctx, pin.agent, req)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s pinned to %s. Live sessions keep their builds.", name, packageLabel(pin.agent, a)), nil
	}}
}

func (d *dashboard) launchKey(key string) uiAction {
	o := &d.launch
	switch key {
	case "p":
		if o.agent != "shell" {
			o.private = !o.private
		}
	case "o":
		if offline != "true" {
			o.noNet = !o.noNet
			if o.noNet {
				o.nix = false
			}
		}
	case "g":
		o.git = !o.git
	case "n":
		if !o.noNet {
			o.nix = !o.nix
		}
	case "t":
		o.tmux = !o.tmux
	case "s":
		if o.agent != "shell" {
			o.shell = !o.shell
		}
	case "c":
		names, err := d.root.presetNames()
		d.dialog, d.presets, d.presetIndex = "preset", names, 0
		d.reviewReady, d.reviewProblem, d.scroll = false, "", 0
		switch {
		case err != nil:
			d.reviewProblem = err.Error()
		case len(names) == 0:
			d.reviewProblem = "No user presets. See dam presets --help."
		default:
			d.previewPreset()
		}
	case "enter":
		d.dialog = ""
		opts := *o
		return uiAction{foreground: func() error {
			real, err := d.root.canonical(opts.project)
			if err != nil {
				return err
			}
			if real != opts.project {
				return errors.New("project changed, reopen the launch form")
			}
			return d.root.launch(opts)
		}}
	}
	return uiAction{}
}

func (d *dashboard) previewPreset() {
	d.review = d.launch
	d.reviewReady, d.reviewProblem, d.scroll = false, "", 0
	if err := d.root.applyPreset(&d.review, d.presets[d.presetIndex]); err != nil {
		d.reviewProblem = err.Error()
	}
}

func (d *dashboard) openLaunch(bare bool) {
	o := options{agent: "shell", project: d.project, fresh: true, shell: bare}
	o.noNet = offline == "true"
	if d.onPins {
		pin := d.pins[d.selPin]
		o.profile = pin.profile
		if !bare {
			o.agent = pin.agent
		}
	} else {
		s := d.live[d.selSession]
		o.profile = s.Profile
		if !bare {
			// Another instance uses the current pin. Never copy arbitrary host
			// grants, credentials or command arguments from the previous launch.
			o.agent, o.project = s.Agent, s.Project
			o.noNet, o.private = o.noNet || s.NoNetwork, s.Private
			if !s.shareProviderEnv() {
				o.providerEnv = off
			}
			o.shell = s.Agent == "shell" || s.Mode == "shell"
		}
	}
	dir, err := d.root.canonical(o.project)
	if err != nil {
		d.message = err.Error()
		return
	}
	o.project = dir
	d.launch = o
	d.dialog = "launch"
}

// Follow an agent/profile across projects, including instances using older
// builds. Keep the rest of the table visible and the matching pin selected.
func (d *dashboard) visitInstance() {
	if !d.onPins {
		s := d.live[d.selSession]
		if s.Agent == "shell" {
			d.message = "A bare shell has no agent package."
			return
		}
		d.selPin = slices.IndexFunc(d.pins, func(p uiPin) bool {
			return p.agent == s.Agent && p.profile == s.Profile
		})
		if d.selPin < 0 {
			d.selPin = 0
			d.message = "Package unavailable."
			return
		}
	}
	p := d.pins[d.selPin]
	var matches []int
	for i, s := range d.live {
		if s.Agent == p.agent && s.Profile == p.profile {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		d.message = "No instances for this package. Press Enter to launch."
		return
	}
	next := 0
	if !d.onPins {
		next = (slices.Index(matches, d.selSession) + 1) % len(matches)
	}
	d.onPins, d.selSession = false, matches[next]
	d.message = fmt.Sprintf("%s / %s   instance %d of %d   v next   2 package", p.agent, p.profile, next+1, len(matches))
}

func (d *dashboard) key(key string) uiAction {
	if key == "ctrl-c" {
		return uiAction{quit: true}
	}
	if d.dialog != "" {
		switch {
		case d.dialog == "preset" && (key == "esc" || key == "q"):
			d.dialog, d.scroll = "launch", 0
		case d.dialog == "preset" && len(d.presets) != 0 && (key == "left" || key == "right" || key == "c"):
			step := 1
			if key == "left" {
				step = -1
			}
			d.presetIndex = (d.presetIndex + step + len(d.presets)) % len(d.presets)
			d.previewPreset()
		case d.dialog == "preset" && key == "y" && d.reviewReady:
			d.launch = d.review
			return d.launchKey("enter")
		case key == "esc" || key == "q":
			d.dialog = ""
		case d.dialog == "help" || d.dialog == "info" || d.dialog == "preset":
			switch key {
			case "j", "down":
				d.scroll++
			case "k", "up":
				d.scroll = max(0, d.scroll-1)
			case "page-up":
				d.scroll = max(0, d.scroll-5)
			case "page-down":
				d.scroll += 5
			default:
				if d.dialog != "preset" {
					d.dialog = ""
				}
			}
		case d.dialog == "launch":
			return d.launchKey(key)
		case key == "y" || key == "Y":
			return d.confirm()
		default:
			d.dialog = ""
		}
		return uiAction{}
	}
	d.message = ""
	d.scroll = 0
	switch key {
	case "q", "esc":
		return uiAction{quit: true}
	case "?", "h":
		d.dialog = "help"
	case "tab", "left", "right":
		d.onPins = !d.onPins || len(d.live) == 0
	case "1":
		d.onPins = len(d.live) == 0
	case "2":
		d.onPins = true
	case "p":
		d.cycleProfile()
	case "v":
		d.visitInstance()
	case "n":
		d.openLaunch(false)
	case "i":
		d.dialog = "info"
	case "j", "k", "up", "down", "page-up", "page-down", "home", "end", "g", "G":
		d.move(key)
	default:
		if d.busy != "" && (key == "u" || key == "b" || key == "r") {
			d.message = "Wait for the current action to finish."
			break
		}
		switch {
		case key == "r":
			return d.root.refreshAction()
		case key == "s":
			d.openLaunch(true)
		case key == "enter" && d.onPins:
			d.openLaunch(false)
		case key == "enter":
			s := d.live[d.selSession]
			return uiAction{foreground: func() error { return s.join(options{agent: s.Agent, project: s.Project, shell: true}) }}
		case key == "x" && !d.onPins:
			d.target = d.live[d.selSession]
			d.dialog = "stop"
		case (key == "u" || key == "b") && d.onPins:
			d.pin = d.pins[d.selPin]
			if key == "b" && d.pin.previous.StorePath == "" {
				d.message = "No previous package in this profile."
				break
			}
			d.dialog = "update"
			if key == "b" {
				d.dialog = "rollback"
			}
		}
	}
	return uiAction{}
}
