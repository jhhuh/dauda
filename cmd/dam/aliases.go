package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

const aliasesHelp = `Usage: dam aliases [bash|zsh|fish|sh] [options] [AGENT...]

Print aliases for claude, opencode, opencode2 and codex, or only the named
agents. The default is Bash. No shell configuration files are modified.
Each alias runs dam in the current directory and passes all arguments to
the agent. Put dam on PATH before adding the line for your shell.

  Bash   ~/.bashrc                  eval "$(dam aliases bash)"
  Zsh    ~/.zshrc                   source <(dam aliases zsh)
  Fish   ~/.config/fish/config.fish dam aliases fish | source
  sh     interactive startup file   eval "$(dam aliases sh)"

For trusted projects, aliases default to --workstation --shared --new.
  --workstation      Add --git --gh-config --nix --ssh-agent --display --audio --gpu
  --no-workstation   Start without these automatic grants
  --shared           Use --agent-state --provider-env (also --host-state)
  --no-shared        Use --no-agent-state --no-provider-env (also --private)

--agent-state shares writable login, settings and history. --provider-env
automatically passes the selected agent's supported provider variables.
--no-provider-env leaves credentials stored in shared files accessible.

Use --no-<grant> to omit a resource, e.g. --no-ssh-agent or --no-display.
Missing services are skipped at launch. An explicit positive flag requires
the service. --gh-token always needs an explicit request. GitHub config
may itself contain tokens. Only grant Nix daemon access to trusted projects.

  --explain          Show expanded flags on this host as shell comments
  --shell SHELL      Alternative to the first positional argument
  --profile NAME     Select a Dauda profile
  --preset NAME      Use a named preset in place of workstation defaults
  --no-network       Isolate networking, omit automatic host socket grants
  --new / --no-new   Fresh instance or ordinary primary instance rules
  --tmux / --no-tmux Enable or disable tmux
  --undo             Emit commands to remove the aliases from this shell

Examples for Bash

  dam aliases --explain --no-audio --no-nix
  eval "$(dam aliases bash --no-workstation --no-shared --profile trial opencode2)"
  eval "$(dam aliases bash --undo opencode2)"
  command codex --version    # run the host CLI once
`

func emitAliases(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("aliases", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	shell := "bash"
	if len(args) > 0 {
		switch args[0] {
		case "bash", "zsh", "sh", "fish":
			shell, args = args[0], args[1:]
		}
	}
	fs.StringVar(&shell, "shell", shell, "")
	var profile, presetName string
	fs.Func("preset", "", func(name string) error {
		if !profileName.MatchString(name) || presetName != "" {
			return errors.New("expected one preset name")
		}
		presetName = name
		return nil
	})
	fs.Func("profile", "", func(name string) error {
		if !profileName.MatchString(name) {
			return errors.New("invalid profile name")
		}
		profile = name
		return nil
	})
	undo := fs.Bool("undo", false, "")
	explain := fs.Bool("explain", false, "")
	// Only fixed flag names and validated identifiers enter shell source.
	// Never interpolate an environment value, a project path or arbitrary argv.
	resources := bindResources(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(out, aliasesHelp)
			return err
		}
		return err
	}
	switch shell {
	case "bash", "zsh", "fish", "sh":
	default:
		return fmt.Errorf("unsupported shell %q (choose bash, zsh, fish or sh)", shell)
	}
	names := fs.Args()
	if len(names) == 0 {
		names = agentNames
	}
	for _, name := range names {
		if _, ok := agents[name]; !ok {
			return fmt.Errorf("unknown agent %q (see dam aliases --help)", name)
		}
	}
	if *explain && *undo {
		return errors.New("choose either --explain or --undo")
	}
	resources.aliasDefaults(presetName)
	o := options{preset: presetName}
	skipped, err := resources.apply(&o, *explain)
	if err != nil {
		return err
	}
	var flags []string
	if profile != "" {
		flags = append(flags, "--profile", profile)
	}
	if presetName != "" {
		flags = append(flags, "--preset", presetName)
	}
	if *explain {
		// Do not assume a named preset's state settings before launch.
		if o.private {
			flags = append(flags, "--no-agent-state")
		} else if o.host || presetName == "" {
			flags = append(flags, "--agent-state")
		}
		if o.providerEnv != unset || presetName == "" {
			flags = append(flags, o.providerEnv.or(on).flag("provider-env"))
		}
	} else {
		for _, name := range []string{"workstation", "shared", "agent-state", "provider-env"} {
			if value := resources[name]; value != unset {
				flags = append(flags, value.flag(name))
			}
		}
	}
	for _, g := range o.grantFlags() {
		value := resources[g.name]
		if _, member := workstationGrants[g.name]; *explain && presetName == "" && member {
			value = off
			if *g.on {
				value = on
			}
		}
		if value != unset {
			flags = append(flags, value.flag(g.name))
		}
	}
	if o.noNet {
		flags = append(flags, "--no-network")
	}
	if o.fresh {
		flags = append(flags, "--new")
	}
	if o.tmux {
		flags = append(flags, "--tmux")
	}
	var script strings.Builder
	// Explanations remain inert if accidentally sourced by a shell.
	if len(skipped) != 0 {
		fmt.Fprintf(&script, "# Skipped %s\n", strings.Join(skipped, ", "))
	}
	if *explain && presetName != "" {
		fmt.Fprintf(&script, "# Named preset read at launch. Inspect with dam presets %s\n", presetName)
	}
	for _, name := range names {
		if *undo {
			if shell == "fish" {
				fmt.Fprintf(&script, "functions --erase %s\n", name)
			} else {
				fmt.Fprintf(&script, "unalias %s 2>/dev/null || :\n", name)
			}
			continue
		}
		cmd := strings.Join(append(append([]string{"dam", name}, flags...), "--"), " ")
		if *explain {
			fmt.Fprintln(&script, "#", cmd)
			continue
		}
		switch shell {
		case "fish":
			fmt.Fprintf(&script, "alias %s '%s'\n", name, cmd)
		case "zsh":
			fmt.Fprintf(&script, "alias -- '%s=%s'\n", name, cmd)
		default:
			fmt.Fprintf(&script, "alias %s='%s'\n", name, cmd)
		}
	}
	_, err = io.WriteString(out, script.String())
	return err
}
