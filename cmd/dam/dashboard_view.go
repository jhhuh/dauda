package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

// Keep names and error messages from injecting terminal escapes or line breaks.
// Overestimate joined emoji. A wide path should never wrap into another row.
func uiText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, s)
}

func cellWidth(r rune) int {
	switch {
	case r < 0x0300:
		return 1
	case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r):
		return 0
	case r >= 0x1100 && (r <= 0x115f || r == 0x2329 || r == 0x232a ||
		r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 || r >= 0xf900 && r <= 0xfaff ||
		r >= 0xfe10 && r <= 0xfe6f || r >= 0xff01 && r <= 0xff60 || r >= 0xffe0 && r <= 0xffe6 ||
		r >= 0x1f000 && r <= 0x1faff || r >= 0x20000 && r <= 0x3fffd):
		return 2
	}
	return 1
}

func width(s string) int {
	n := 0
	for _, r := range s {
		n += cellWidth(r)
	}
	return n
}

func fit(s string, n int) string {
	if n <= 0 {
		return ""
	}
	s = uiText(s)
	if w := width(s); w <= n {
		return s + strings.Repeat(" ", n-w)
	}
	used := 0
	for i, r := range s {
		if used+cellWidth(r) >= n {
			return s[:i] + "…" + strings.Repeat(" ", n-used-1)
		}
		used += cellWidth(r)
	}
	return s
}

func shortPath(s string, n int) string {
	s = uiText(s)
	if width(s) <= n || n < 2 {
		return s
	}
	rs := []rune(s)
	used := 1
	for i := len(rs) - 1; i >= 0; i-- {
		used += cellWidth(rs[i])
		if used > n {
			return "…" + string(rs[i+1:])
		}
	}
	return s
}

func (d *dashboard) path(path string) string {
	if within(d.root.home, path) {
		return "~" + strings.TrimPrefix(path, d.root.home)
	}
	return path
}

func packageLabel(agent string, a artifact) string {
	if a.StorePath == "" {
		return "—"
	}
	if v := versionOf(agent, a.StorePath); v != "" {
		return v
	}
	return "custom"
}

// A rollback can switch between two builds with the same version.
func buildLabel(agent string, a artifact) string {
	label := packageLabel(agent, a)
	if validStore.MatchString(a.StorePath) {
		label += " · " + strings.TrimPrefix(a.StorePath, "/nix/store/")[:10]
	}
	return label
}

func releaseLabel(r release) string {
	if r.Version == "" {
		return "—"
	}
	if r.stale() {
		return r.Version + "*"
	}
	return r.Version
}

func access(s session) (string, string) {
	state, net := "host", "shared"
	if s.Private || s.Agent == "shell" {
		state = "private"
	}
	if s.NoNetwork {
		net = "off"
	}
	return state, net
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	age := max(0, time.Since(t))
	switch {
	case age < time.Minute:
		return fmt.Sprintf("%ds", int(age.Seconds()))
	case age < time.Hour:
		return fmt.Sprintf("%dm", int(age.Minutes()))
	case age < 48*time.Hour:
		return fmt.Sprintf("%dh", int(age.Hours()))
	default:
		return fmt.Sprintf("%dd", int(age.Hours()/24))
	}
}

func (d *dashboard) scope() string {
	if d.profile == "" {
		return "All profiles"
	}
	return "Profile " + d.profile
}

func (d *dashboard) counts() (renew, update, waiting int) {
	behind := map[string]bool{}
	for _, s := range d.live {
		if s.Status == "renewal available" {
			renew++
		}
	}
	for _, p := range d.pins {
		status := p.status()
		if strings.Contains(status, "update available") {
			update++
		}
		if strings.Contains(status, "waiting for Numtide") {
			behind[p.agent] = true
		}
	}
	waiting = len(behind)
	return
}

func (d *dashboard) summary(full bool) string {
	renew, updates, waiting := d.counts()
	s := fmt.Sprintf("%d live   %d to renew   %d update", len(d.live), renew, updates)
	if updates != 1 {
		s += "s"
	}
	if full {
		s += fmt.Sprintf("   %d waiting for Numtide", waiting)
	}
	return s
}

func (d *dashboard) snapshot(out io.Writer) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "DAUDA   %s   %s\n\n", d.scope(), d.summary(true))
	fmt.Fprintln(w, "Instances")
	if len(d.live) == 0 {
		fmt.Fprintln(w, "No live sessions.")
	} else {
		fmt.Fprintln(w, "INSTANCE\tPROFILE\tPRESET\tRUNNING\tSTATE\tNETWORK\tAGE\tSTATUS\tPROJECT")
		for _, s := range d.live {
			state, net := access(s)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", uiText(s.ID), s.Profile, uiText(s.Preset), packageLabel(s.Agent, s.Artifact), state, net, ago(s.Started), s.Status, uiText(s.Project))
		}
	}
	fmt.Fprintln(w, "\nAgent packages")
	fmt.Fprintln(w, "AGENT\tPROFILE\tPINNED\tNUMTIDE\tOFFICIAL\tLIVE\tSTATUS")
	for _, pin := range d.pins {
		status := pin.status()
		if pin.Hold {
			status += ", auto-upgrade paused"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", pin.agent, pin.profile, packageLabel(pin.agent, pin.current), uiText(releaseLabel(pin.Numtide)), uiText(releaseLabel(pin.Official)), pin.live, status)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if d.problem != "" {
		return fmt.Errorf("reading dashboard: %s", uiText(d.problem))
	}
	return nil
}

const (
	brand     = "1;38;5;16;48;5;80"
	bright    = "1"
	accent    = "1;38;5;80"
	muted     = "38;5;245"
	labels    = "38;5;109"
	good      = "38;5;78"
	warn      = "38;5;215"
	bad       = "1;38;5;203"
	highlight = "1;38;5;231;48;5;24"
)

// Each row is rendered independently so the terminal only repaints changed rows.
type screen struct {
	w, h  int
	color bool
	wrap  bool
	rows  []string
}

func (v *screen) paint(style, s string) string {
	if style == "" || !v.color {
		return s
	}
	return "\033[" + style + "m" + s + "\033[0m"
}

func (v *screen) line(style, s string) {
	v.rows = append(v.rows, v.paint(style, strings.TrimRight(fit(s, v.w), " ")))
}

func (v *screen) section(title, right string, active bool) {
	title, right = uiText(title), uiText(right)
	style := labels
	if active {
		style = accent
		title = "▸ " + title
	} else {
		title = "  " + title
	}
	left := title + "  "
	space := v.w - width(left) - width(right) - 2
	if space < 1 {
		v.line(style, title)
		return
	}
	v.rows = append(v.rows, v.paint(style, left)+v.paint(muted, strings.Repeat("─", space)+"  "+uiText(right)))
}

func (v *screen) pair(label, value string) {
	n := min(12, v.w/3)
	if v.wrap {
		value = uiText(value)
		for width(value) > v.w-n {
			cells := 0
			for i, r := range value {
				cells += cellWidth(r)
				if cells > v.w-n {
					v.rows = append(v.rows, v.paint(labels, fit("  "+label, n))+value[:i])
					label, value = "", value[i:]
					break
				}
			}
		}
	}
	v.rows = append(v.rows, v.paint(labels, fit("  "+label, n))+strings.TrimRight(fit(value, v.w-n), " "))
}

func (v *screen) bottom(line, keys string) {
	for len(v.rows) < v.h-2 {
		v.line("", "")
	}
	v.line(warn, line)
	v.line(accent, keys)
}

func (v *screen) tableRow(selected, header bool, columns, status string) {
	prefix, style, tone := "  ", "", good
	switch {
	case header:
		style, tone = labels, labels
	case selected:
		prefix, style, tone = "› ", highlight, highlight
	case strings.Contains(status, "error") || status == "unknown":
		tone = bad
	case status == "unselected" || status == "not checked":
		tone = muted
	case status != "current" && status != "running":
		tone = warn
	}
	left := prefix + columns
	w := max(1, v.w-width(left))
	v.rows = append(v.rows, v.paint(style, left)+v.paint(tone, fit(status, w)))
}

func tableWindow(n, sel, limit int) (int, int, string) {
	end := min(n, limit)
	start := min(max(0, sel-limit/2), n-end)
	label := fmt.Sprintf("%d", n)
	if n > limit {
		label = fmt.Sprintf("%d–%d of %d", start+1, start+end, n)
	}
	return start, start + end, label
}

func (d *dashboard) sessionTable(v *screen, limit int) {
	start, end, label := tableWindow(len(d.live), d.selSession, limit)
	if !d.onPins && d.profile == "" && v.w < 62 {
		label = d.live[d.selSession].Profile + " · " + label
	}
	v.section("1  Instances", label, !d.onPins)
	if len(d.live) == 0 {
		v.line(muted, "   No live sessions. Enter to launch.")
		return
	}
	profile, ver, state, net, age := 0, 0, 0, 0, 0
	if v.w >= 52 {
		ver = 10
	}
	if v.w >= 62 && d.profile == "" {
		profile = 11
	}
	if v.w >= 83 {
		state = 9
	}
	if v.w >= 91 {
		net = 8
	}
	if v.w >= 97 {
		age = 6
	}
	if v.w >= 112 && profile != 0 {
		profile = 16
	}
	// An agent and project can have multiple instances with identical
	// versions and permissions. Keep the full ID even in narrow terminals.
	idW, presetW := 11, 0
	for _, s := range d.live {
		idW = max(idW, min(21, width(s.ID)+1))
		if s.Preset != "" && v.w >= 74 {
			presetW = 12
		}
	}
	if presetW > 0 && v.w < 96 {
		profile = 0
	}
	statusW := min(18, v.w/3)
	projectW := max(5, v.w-2-idW-presetW-profile-ver-state-net-age-statusW)
	draw := func(i int, id, project, name, preset, version, access, network, elapsed, status string) {
		left := column(id, idW) + column(shortPath(project, projectW-1), projectW) + column(name, profile) + column(preset, presetW) + column(version, ver) + column(access, state) + column(network, net) + column(elapsed, age)
		v.tableRow(!d.onPins && i == d.selSession, i < 0, left, status)
	}
	draw(-1, "INSTANCE", "PROJECT", "PROFILE", "PRESET", "RUNNING", "STATE", "NET", "AGE", "STATUS")
	for i := start; i < end; i++ {
		s := d.live[i]
		state, network := access(s)
		draw(i, s.ID, d.path(s.Project), s.Profile, s.Preset, packageLabel(s.Agent, s.Artifact), state, network, ago(s.Started), s.Status)
	}
}

func column(text string, n int) string {
	if n == 0 {
		return ""
	}
	return fit(text, n-1) + " "
}

func (d *dashboard) packageTable(v *screen, limit int) {
	start, end, label := tableWindow(len(d.pins), d.selPin, limit)
	if d.onPins && d.profile == "" && v.w < 68 {
		label = d.pins[d.selPin].profile + " · " + label
	}
	v.section("2  Agent packages", label, d.onPins)
	profile, numtide, official, live := 0, 0, 0, 0
	if v.w >= 49 {
		numtide = 10
	}
	if v.w >= 58 {
		official = 10
	}
	if v.w >= 68 && d.profile == "" {
		profile = 11
	}
	if v.w >= 45 {
		live = 5
	}
	if v.w >= 100 && profile != 0 {
		profile = 17
	}
	draw := func(i int, agent, name, pin, nix, pub, count, status string) {
		left := column(agent, 11) + column(name, profile) + column(pin, 10) + column(nix, numtide) + column(pub, official) + column(count, live)
		v.tableRow(d.onPins && i == d.selPin, i < 0, left, status)
	}
	draw(-1, "AGENT", "PROFILE", "PINNED", "NUMTIDE", "OFFICIAL", "LIVE", "STATUS")
	for i := start; i < end; i++ {
		p := d.pins[i]
		draw(i, p.agent, p.profile, packageLabel(p.agent, p.current), releaseLabel(p.Numtide), releaseLabel(p.Official), fmt.Sprint(p.live), p.status())
	}
}

func checkLabel(r release) string {
	if r.Failure != "" {
		return "stale · " + r.Failure
	}
	if r.Checked.IsZero() {
		return "not checked"
	}
	return releaseLabel(r) + " · " + ago(r.Checked) + " ago"
}

func (d *dashboard) details(v *screen, full bool) {
	if d.onPins {
		p := d.pins[d.selPin]
		right := fmt.Sprintf("%d live", p.live)
		if p.Hold {
			right += " · auto-upgrade paused"
		}
		v.section(p.agent+" / "+p.profile, right, true)
		v.pair("Launch", shortPath(d.path(d.project), v.w-12))
		if p.problem != "" {
			v.pair("Error", p.problem)
		}
		if p.current.StorePath != "" {
			v.pair("Pin", p.current.StorePath)
		} else {
			v.pair("Pin", "First launch fetches this package from Numtide.")
		}
		v.pair("Official", checkLabel(p.Official))
		v.pair("Numtide", checkLabel(p.Numtide))
		if p.previous.StorePath != "" {
			v.pair("Previous", p.previous.StorePath)
		}
		if full {
			v.pair("Profile", p.profile)
			v.pair("Directory", d.project)
			v.pair("Release", p.status())
			if p.Numtide.Rev != "" {
				v.pair("Revision", p.Numtide.Rev)
				v.pair("Candidate", p.Numtide.Path)
			}
			if p.current.StorePath != "" {
				v.pair("Program", p.current.Executable)
			}
			for _, s := range d.live {
				if s.Agent == p.agent && s.Profile == p.profile {
					v.pair("Instance", s.ID+" · "+s.Status+" · "+d.path(s.Project))
				}
			}
			v.line("", "")
			v.line(muted, "  Updates change future launches. Existing sessions keep their build.")
		}
		return
	}
	s := d.live[d.selSession]
	state, net := access(s)
	mode := s.Mode
	if s.Tmux {
		mode += " · tmux"
	}
	if s.Extra {
		mode += " · new"
	}
	v.section(s.ID+" / "+s.Profile, ago(s.Started)+" old", true)
	v.pair("Project", shortPath(d.path(s.Project), v.w-12))
	v.pair("Access", state+" state · network "+net+" · "+mode)
	if len(agents[s.Agent].env) > 0 {
		if s.shareProviderEnv() {
			v.pair("Provider", "Automatic provider environment forwarding enabled")
		} else {
			v.pair("Provider", "Automatic provider environment forwarding disabled")
		}
	}
	if s.Preset != "" {
		v.pair("Preset", s.Preset)
	}
	if s.Endpoint != "" {
		v.pair("Client", fmt.Sprintf(`command codex --remote "$(dam endpoint %s)"`, s.ID))
	}
	if s.HasGrants {
		g := strings.Join(s.Grants, ", ")
		if g == "" {
			g = "extra host access"
		}
		v.pair("Grants", g)
	}
	if s.Artifact.StorePath != "" {
		v.pair("Running", s.Artifact.StorePath)
	}
	if s.Release != "" {
		v.pair("Release", s.Release)
	}
	if full {
		for _, path := range s.Packages {
			v.pair("Tool", path)
		}
		v.pair("Started", s.Started.Local().Format(time.RFC3339))
		v.pair("PID", fmt.Sprint(s.NS.PID))
		v.pair("Status", s.Status)
		if s.Endpoint != "" {
			v.pair("Endpoint", s.Endpoint)
		}
		for _, p := range d.pins {
			if s.Profile == p.profile && s.Agent == p.agent {
				v.pair("Pin", p.current.StorePath)
				break
			}
		}
		v.pair("Path", s.Project)
		v.pair("Profile", s.Profile)
	}
}

func (d *dashboard) render(cols, rows int, color bool) []string {
	v := screen{w: max(1, cols-2), h: max(1, rows), color: color}
	if cols < 40 || rows < 10 {
		v.line(bright, "DAUDA")
		v.line(muted, "Resize to 40 × 10 or larger.")
		v.line(accent, "q quit")
		return v.rows[:min(len(v.rows), v.h)]
	}
	right := time.Now().Format("15:04:05")
	if d.watch {
		right = "watching · " + right
	}
	v.rows = append(v.rows, v.paint(brand, " DAUDA ")+v.paint(bright, fit("   "+d.scope(), v.w-7-width(right)))+v.paint(muted, right))
	v.line(labels, "  "+d.summary(v.w >= 60))
	if d.dialog != "" {
		d.drawDialog(&v)
		return v.rows
	}
	gap, details := 0, 0
	if rows >= 20 {
		gap = 1
		details = 4
	}
	if rows >= 23 {
		details = 6
	}
	if rows >= 27 {
		details = 8
	}
	if gap == 1 {
		v.line("", "")
	}
	if rows < 14 {
		if d.onPins {
			d.packageTable(&v, rows-6)
		} else {
			d.sessionTable(&v, rows-6)
		}
	} else {
		avail := rows - 8 - 2*gap - details
		ns := min(max(1, len(d.live)), max(1, avail/2))
		np := min(len(d.pins), avail-ns)
		ns = avail - np
		d.sessionTable(&v, ns)
		if gap == 1 {
			v.line("", "")
		}
		d.packageTable(&v, np)
	}
	if details > 0 {
		v.line("", "")
		d.details(&v, false)
	}
	if len(v.rows) > rows-2 {
		v.rows = v.rows[:rows-2]
	}
	msg := d.message
	if d.busy != "" {
		msg = d.busy + " …"
	}
	if d.problem != "" {
		msg = d.problem
	}
	if msg == "" {
		msg = "  Enter shell   n new   v next instance   i details   x stop   s shell"
		if d.onPins {
			msg = "  Enter launch   v instances   u update   b rollback   i details   s shell"
		}
		if width(msg) > v.w {
			msg = "Enter shell  n new  v next  i  x stop"
			if d.onPins {
				msg = "Enter run  v instances  u  b  i info"
			}
		}
	}
	keys := "  Tab switch   ↑↓ select   p profile   r check releases   ? help   q quit"
	if v.w < width(keys) {
		keys = "Tab switch  ↑↓  p  r check  ?  q quit"
	}
	v.bottom(msg, keys)
	return v.rows
}

func (d *dashboard) drawDialog(v *screen) {
	title, keys := "", "Esc back"
	v.wrap = d.dialog == "help" || d.dialog == "info" || d.dialog == "preset"
	if !v.wrap && d.needsSpace(v.w+2, v.h) {
		v.line(warn, "Resize to review this action.")
		v.bottom("", "Esc cancel")
		return
	}
	if v.h >= 18 {
		v.line("", "")
	}
	switch d.dialog {
	case "help":
		v.section("Keyboard", "", true)
		v.pair("Tab / 1 2", "Switch tables or jump to instances / packages")
		v.pair("↑↓ / j k", "Move selection · g/G first/last · PgUp/PgDn scroll")
		v.pair("Enter", "Open shell in instance or launch chosen package")
		v.pair("v", "Visit instances of this agent and profile · repeat to cycle")
		v.pair("n", "New instance using the current pin · review grants again")
		v.pair("c", "In a launch form, review resource presets before starting")
		v.pair("i / p", "Inspect selection / cycle profiles")
		v.pair("r", "Check publishers and Numtide on the host")
		v.pair("s", "New shell with no agent")
		v.pair("u / b", "Update package / roll back and pause auto-upgrades")
		v.pair("x", "Stop the selected session and its processes")
		v.pair("q / Esc", "Close dialog or exit the dashboard")
		v.line("", "")
		v.line(muted, "  Local changes appear every second. A * marks stale release data.")
		v.line(muted, "  Session entry opens Bash. Exit the shell to return here.")
		v.line(muted, "  Launches use a new namespace. Exiting ends that sandbox.")
	case "info":
		d.details(v, true)
	case "preset":
		d.reviewReady = false
		title = "Project writable · review all requested access"
		keys = "←→ choose   Esc back"
		count := ""
		if len(d.presets) != 0 {
			count = fmt.Sprintf("%d / %d", d.presetIndex+1, len(d.presets))
		}
		v.section("Review preset", count, true)
		if len(d.presets) != 0 {
			v.pair("Preset", d.presets[d.presetIndex])
		}
		if d.reviewProblem != "" {
			v.pair("Error", d.reviewProblem)
			title = "Cannot launch with this preset."
			break
		}
		o := d.review
		v.pair("Agent", o.agent+" / "+o.profile)
		v.pair("Project", o.project)
		state, net := access(session{Agent: o.agent, Private: o.private, NoNetwork: o.noNet})
		v.pair("Access", state+" state · network "+net)
		if !o.private && o.agent != "shell" {
			v.pair("Host", "Writable login, settings and history")
		}
		if o.nix {
			v.pair("Warning", "The Nix daemon can grant extensive host privileges.")
		}
		if grants := o.grants(); len(grants) > 0 {
			v.pair("Grants", strings.Join(grants, ", "))
		}
		if len(o.env) > 0 {
			v.pair("Env", strings.Join(o.env, ", "))
		}
		for _, share := range o.resources.Shares {
			mode := "Read only"
			if share.Writable {
				mode = "Writable"
			}
			v.pair(mode, share.Path+" → "+sharesDir+"/"+share.Name)
		}
		for _, pkg := range o.resources.Packages {
			v.pair("Tool", pkg)
		}
		d.reviewReady = len(v.rows) <= v.h-2+d.scroll
		if d.reviewReady {
			keys = "←→ choose   y start   Esc back"
		}
	case "stop":
		s := d.target
		v.section("Stop session?", "", true)
		v.pair("Instance", s.ID)
		v.pair("Profile", s.Profile)
		v.pair("Project", shortPath(d.path(s.Project), v.w-12))
		title = "Stops this sandbox and all its processes."
		keys = "y stop   N / Esc cancel"
	case "update", "rollback":
		p := d.pin
		verb, to := "Update", "latest Numtide package"
		if d.dialog == "rollback" {
			verb = "Roll back"
			to = buildLabel(p.agent, p.previous)
		} else if n := p.candidate(); n.Version != "" {
			to = buildLabel(p.agent, artifact{StorePath: n.Path}) + " · Numtide " + n.Rev[:9]
		}
		v.section(verb+" package?", "", true)
		v.pair("Agent", p.agent)
		v.pair("Profile", p.profile)
		v.pair("Current", buildLabel(p.agent, p.current))
		v.pair("Target", to)
		title = "Live sessions keep their builds."
		if d.dialog == "rollback" {
			title = "Pauses auto-upgrades for this pin."
		} else if p.Hold {
			title = "Clears the auto-upgrade pause."
		}
		keys = "y confirm   N / Esc cancel"
	case "launch":
		o := d.launch
		v.section("New sandbox", "", true)
		v.pair("Agent", o.agent+" / "+o.profile)
		v.pair("Project", shortPath(d.path(o.project), v.w-12))
		if v.h >= 18 {
			v.line("", "")
		}
		toggle := func(key, name string, on bool, help string) {
			box := "[ ]"
			if on {
				box = "[x]"
			}
			v.pair(key+"  "+box, fit(name, 18)+help)
		}
		if o.agent != "shell" {
			state := "Shares writable login and history"
			if o.private {
				state = "Separate state for this project"
			}
			toggle("p", "Private state", o.private, state)
		}
		net := "Shared host network"
		if o.noNet {
			net = "Separate network namespace"
		}
		toggle("o", "Offline", o.noNet, net)
		toggle("g", "Git config", o.git, "Read host Git settings")
		if !o.noNet {
			toggle("n", "Nix daemon", o.nix, "Can grant extensive host privileges")
		}
		if o.agent != "shell" {
			toggle("s", "Shell only", o.shell, "Start Bash with the agent on PATH")
		}
		toggle("t", "tmux", o.tmux, "Run in a fresh tmux session")
		title = "Project is writable. Exit the launched program to return."
		if o.nix {
			title = "The host Nix daemon can grant extensive host privileges."
		}
		keys = "Enter start   c presets   Esc cancel"
	}
	if len(v.rows) > v.h-2 {
		n := v.h - 4
		d.scroll = min(d.scroll, len(v.rows)-2-n)
		start := 2 + d.scroll
		v.rows = append(v.rows[:2], v.rows[start:start+n]...)
		keys = "↑↓ scroll   Esc back"
		if d.dialog == "preset" {
			keys = "←→ choose   ↑↓ scroll   Esc back"
			if d.reviewReady {
				keys = "←→ choose   ↑↓   y start   Esc back"
			}
		}
	}
	v.bottom(title, keys)
}

func (d *dashboard) needsSpace(cols, rows int) bool {
	if cols < 40 || rows < 10 {
		return true
	}
	switch d.dialog {
	case "launch":
		return cols < 58 || rows < 14 || len(d.launch.agent)+len(d.launch.profile)+3 > cols-14
	case "update", "rollback":
		return len(d.pin.profile) > cols-14
	case "stop":
		return len(d.target.Profile) > cols-14
	}
	return false
}
