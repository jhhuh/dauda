"""Check shell startup and forwarding without executing an agent or using the network."""
import os
from pathlib import Path
import shutil
import subprocess as sp
import sys
import tempfile

DAM = Path(sys.argv[1]).resolve()
BASH = shutil.which("bash")
AGENTS = ["claude", "opencode", "opencode2", "codex"]
SHELLS = {
    "bash": ([BASH, "--norc", "-O", "expand_aliases"], 'eval "$(dam aliases bash%s)"'),
    "sh": ([BASH, "--posix", "-O", "expand_aliases"], 'eval "$(dam aliases sh%s)"'),
    "zsh": (["zsh", "-f"], 'source <(dam aliases zsh%s)'),
    "fish": (["fish", "--no-config"], 'dam aliases fish%s | source'),
}


def check(home, name, shell, load):
    # Use the real generator. A stand-in for dam records the resulting argv.
    stub = home / "dam"
    stub.write_text(f"#!{BASH}\n" + """
if [[ $1 == aliases ]]; then exec "$REAL_DAM" "$@"; fi
printf '%s\\0' "$@"
""")
    stub.chmod(0o755)
    for agent in AGENTS:
        host = home / agent
        host.write_text(f"#!{BASH}\nprintf 'host\\0'\n")
        host.chmod(0o755)
    env = dict(HOME=str(home), PATH=str(home) + ":" + os.environ["PATH"],
               REAL_DAM=str(DAM), TERM="dumb", LC_ALL="C.UTF-8")
    # A system-wide zshenv can rebuild PATH even with zsh -f.
    path = 'set -gx PATH $HOME $PATH' if name == "fish" else 'export PATH="$HOME:$PATH"'
    cmd = [path, load % ""]
    expected = []
    for agent in AGENTS:
        cmd.append(agent + """ --help 'words and spaces' '' '$(touch BAD)' 'a;b' -- --profile goat""")
        expected += [agent, "--workstation", "--shared", "--new", "--",
                     "--help", "words and spaces", "", "$(touch BAD)", "a;b",
                     "--", "--profile", "goat"]
    cmd += ["command codex --version", load % " --undo", "codex --version",
            load % " --private --profile trial opencode2", "opencode2 run test",
            "opencode --version", load % " --undo opencode2", "opencode2 --version",
            load % " --preset review opencode2", "opencode2 --version",
            load % " --no-workstation --no-shared --git codex", "codex resume --last",
            load % " --no-nix --no-audio --no-provider-env --no-new claude", "claude --continue",
            load % " --explain", "claude --no-shared"]
    claude_flags = ["claude", "--workstation", "--shared", "--no-provider-env", "--no-nix", "--no-audio", "--"]
    expected += ["host", "host", "opencode2", "--profile", "trial", "--workstation",
                 "--no-shared", "--new", "--", "run", "test", "host", "host",
                 "opencode2", "--preset", "review", "--", "--version",
                 "codex", "--no-workstation", "--no-shared", "--git", "--", "resume", "--last",
                 *claude_flags, "--continue", *claude_flags, "--no-shared"]
    # Source as a startup script. Some shells parse all of a -c command
    # before any aliases in that command have been defined.
    script = home / "startup"
    script.write_text("\n".join(cmd) + "\n")
    result = sp.run([*shell, str(script)], env=env, cwd=home, capture_output=True,
                    timeout=15)
    assert result.returncode == 0, (name, result.stderr)
    assert result.stdout.decode().split("\0") == expected + [""], (name, result)
    assert not (home / "BAD").exists()
    print(f"{name}: forwarding, host bypass and removal OK")


for name, (shell, load) in SHELLS.items():
    with tempfile.TemporaryDirectory() as tmp:
        check(Path(tmp), name, shell, load)
