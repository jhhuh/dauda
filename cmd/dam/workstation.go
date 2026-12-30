package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
)

// An explicit flag takes precedence over its bundle, independently of order.
// Track omitted flags separately so a named preset can still set its defaults.
type choice int8

const (
	unset choice = iota
	on
	off
	conflict
)

func (c choice) or(fallback choice) choice {
	if c == unset {
		return fallback
	}
	return c
}

func (c choice) flag(name string) string {
	if c == off {
		return "--no-" + name
	}
	return "--" + name
}

type resourceFlags map[string]choice

func bindResources(fs *flag.FlagSet) resourceFlags {
	r := resourceFlags{}
	bind := func(key, name string, positive bool) {
		fs.BoolFunc(key, "", func(value string) error {
			enable, err := strconv.ParseBool(value)
			if err != nil {
				return err
			}
			side := off
			if enable == positive {
				side = on
			}
			if prev := r[name]; prev != unset && prev != side {
				r[name] = conflict
				return nil
			}
			r[name] = side
			return nil
		})
	}
	pair := func(name string) {
		bind(name, name, true)
		bind("no-"+name, name, false)
	}
	for _, name := range []string{"workstation", "shared", "agent-state", "provider-env", "network", "new", "tmux"} {
		pair(name)
	}
	bind("private", "shared", false)
	bind("host-state", "shared", true)
	var req accessRequest
	for _, grant := range req.grantFlags() {
		pair(grant.name)
	}
	return r
}

// The alias generator supplies defaults but never captures host availability.
// A named preset supplies its own grants, state policy and fresh instance.
func (r resourceFlags) aliasDefaults(preset string) {
	if preset == "" {
		r["workstation"] = r["workstation"].or(on)
		r["shared"] = r["shared"].or(on)
		// A primary sandbox with extra grants cannot be joined automatically.
		if r["workstation"] == on {
			r["new"] = r["new"].or(on)
		}
	}
}

// Translate the bundles into ordinary inputs to the existing permission check.
// probe is false when printing portable shell definitions.
func (r resourceFlags) apply(o *options, probe bool) ([]string, error) {
	for name, side := range r {
		if side == conflict {
			if name == "shared" || name == "agent-state" {
				return nil, errStateConflict
			}
			return nil, fmt.Errorf("choose either --%s or --no-%s", name, name)
		}
	}
	if r["workstation"] == on && o.preset != "" {
		return nil, errors.New("choose either --workstation or --preset")
	}
	if r["new"] == off && (o.preset != "" || o.stdio || o.server) {
		return nil, errors.New("presets and app servers require a fresh instance")
	}
	if o.enter && r["workstation"] != unset {
		return nil, errors.New("cannot change workstation access when entering a live sandbox")
	}
	o.fresh, o.tmux = r["new"] == on, r["tmux"] == on
	o.noNet = r["network"] == off
	state := r["agent-state"].or(r["shared"])
	o.private, o.host = state == off, state == on
	o.providerEnv = r["provider-env"].or(r["shared"])
	// A standalone directory opt-out changes only that directory. A private
	// named preset still suppresses automatic variables unless requested.
	if state == off && o.preset == "" {
		o.providerEnv = o.providerEnv.or(on)
	}
	for _, g := range o.grantFlags() {
		if r[g.name] == off && (o.preset != "" || o.enter) {
			return nil, fmt.Errorf("--no-%s cannot remove access from a named preset or live sandbox", g.name)
		}
		*g.on = r[g.name] == on
	}
	var skipped []string
	if probe && r["workstation"] == on {
		skipped = r.workstation(&o.accessRequest)
	}
	return skipped, o.resolveAccess(accessRequest{})
}

// This allowlist is shared by --workstation and --explain. In particular,
// adding a new grant never enables it automatically for existing aliases.
var workstationGrants = map[string]struct {
	needsNetwork bool
	available    func() bool
}{
	"git":       {},
	"gh-config": {},
	"nix":       {true, func() bool { return socket(nixSocket) }},
	"ssh-agent": {true, func() bool { return socket(os.Getenv("SSH_AUTH_SOCK")) }},
	"display": {true, func() bool {
		wayland, x11 := displaySockets()
		return wayland != "" || x11 != ""
	}},
	"audio": {true, func() bool { return len(audioSockets()) > 0 }},
	"gpu": {false, func() bool {
		info, err := os.Stat("/dev/dri")
		return err == nil && info.IsDir()
	}},
}

func (r resourceFlags) workstation(req *accessRequest) []string {
	var skipped []string
	for _, g := range req.grantFlags() {
		service, ok := workstationGrants[g.name]
		if !ok || *g.on {
			continue // explicit positive grants remain mandatory
		}
		switch {
		case r[g.name] == off:
			skipped = append(skipped, g.name+" (disabled)")
		case service.needsNetwork && (req.noNet || offline == "true"):
			skipped = append(skipped, g.name+" (offline)")
		case service.available != nil && !service.available():
			skipped = append(skipped, g.name+" (unavailable)")
		default:
			*g.on = true
		}
	}
	return skipped
}
