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

  --shell SHELL      Alternative to the first positional argument
  --profile NAME     Select a Dauda profile
  --preset NAME      Start fresh instances with this resource preset
  --private          Use separate project state
  --no-network       Start with an isolated network
  --undo             Emit commands to remove the aliases from this shell

Also accepts --git, --nix, --gh-token, --gh-config, --ssh-agent, --display,
--audio, --gpu, --new and --tmux. Every use of the alias gets these grants.
Examples for Bash:

  eval "$(dam aliases bash --private --profile trial opencode2)"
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
	// Only fixed flag names and validated identifiers enter shell source.
	// Never interpolate an environment value, a project path or arbitrary argv.
	for _, k := range []string{"private", "no-network", "new", "tmux"} {
		fs.Bool(k, false, "")
	}
	var grants accessRequest
	for _, g := range grants.grantFlags() {
		fs.BoolVar(g.on, g.name, false, "")
	}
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
	var flags []string
	if profile != "" {
		flags = append(flags, "--profile", profile)
	}
	if presetName != "" {
		flags = append(flags, "--preset", presetName)
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "profile" && f.Name != "preset" && f.Name != "shell" && f.Name != "undo" && f.Value.String() == "true" {
			flags = append(flags, "--"+f.Name)
		}
	})
	o, err := parseLaunch(names[0], flags)
	if err != nil {
		return err
	}
	if o.noNet && fs.Lookup("no-network").Value.String() != "true" {
		flags = append(flags, "--no-network")
	}
	var script strings.Builder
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
