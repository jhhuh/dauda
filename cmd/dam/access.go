package main

import (
	"errors"
	"fmt"
)

var (
	errStateConflict   = errors.New("conflicting choices for shared and private agent state")
	errNetworkConflict = errors.New("--no-network cannot forward host sockets through --nix, --ssh-agent, --display or --audio")
)

// plan mirrors Dauda.plan in policy/Access.lean. The launcher may force
// isolation, and only the CLI can explicitly require the host login.
func (cli accessRequest) plan(preset accessRequest, forced, host bool) (accessRequest, error) {
	r := accessRequest{
		accessFlags: accessFlags{
			private: cli.private || preset.private,
			noNet:   cli.noNet || preset.noNet || forced,
			nix:     cli.nix || preset.nix,
			ssh:     cli.ssh || preset.ssh,
			display: cli.display || preset.display,
			audio:   cli.audio || preset.audio,
		},
		localGrants: localGrants{
			git:      cli.git || preset.git,
			gh:       cli.gh || preset.gh,
			ghConfig: cli.ghConfig || preset.ghConfig,
			gpu:      cli.gpu || preset.gpu,
		},
	}
	if r.private && host {
		return accessRequest{}, errStateConflict
	}
	if r.noNet && (r.nix || r.ssh || r.display || r.audio) {
		return accessRequest{}, errNetworkConflict
	}
	return r, nil
}

func (o *options) resolveAccess(extra accessRequest) error {
	r, err := o.accessRequest.plan(extra, offline == "true", o.host)
	if err != nil {
		return err
	}
	for _, k := range o.env {
		if !envName.MatchString(k) || reserved(k) {
			return errors.New("invalid or reserved environment variable name")
		}
	}
	o.accessRequest = r
	return nil
}

type grantFlag struct {
	name string
	on   *bool
}

// Keep spelling and order consistent across CLI flags, aliases, presets
// and the grant names shown in the instance registry.
func (r *accessRequest) grantFlags() []grantFlag {
	return []grantFlag{
		{"nix", &r.nix}, {"git", &r.git}, {"gh-token", &r.gh}, {"gh-config", &r.ghConfig},
		{"ssh-agent", &r.ssh}, {"display", &r.display}, {"audio", &r.audio}, {"gpu", &r.gpu},
	}
}

func (p preset) request() (accessRequest, error) {
	var r accessRequest
	r.private, r.noNet = p.Private, p.NoNetwork
	flags := r.grantFlags()
grants:
	for _, name := range p.Grants {
		for _, flag := range flags {
			if flag.name == name {
				*flag.on = true
				continue grants
			}
		}
		return accessRequest{}, fmt.Errorf("unknown preset grant %q", name)
	}
	return r, nil
}
