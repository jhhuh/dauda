"""Run with nix develop -c python3 tests/smoke.py on Linux with user namespaces."""
import json
import os
from pathlib import Path
import pty
import select
import socket
import subprocess as sp
import sys
import tempfile
import time
from contextlib import ExitStack

from websockets.sync.client import unix_connect


def build(*attrs):
    items = sp.check_output(
        ["nix", "build", "--no-link", "--json", *[".#" + a for a in attrs]]
    )
    return [Path(item["outputs"]["out"]) for item in json.loads(items)]


def eventually(check, timeout=15):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        found = check()
        if found:
            return found
        time.sleep(0.05)
    raise RuntimeError("timed out waiting for sandbox")


def preset_checks(tmp, dam, env, project, run, listing, fixture, preset, offline):
    home = Path(env["HOME"])
    presets = home / ".config/dauda/presets"
    presets.mkdir(parents=True)
    (presets / "nix-tools.json").symlink_to(preset)
    assert run("presets").splitlines() == ["nix-tools"]
    assert json.loads(run("presets", "nix-tools"))["packages"] == [str(fixture)]
    assert run("shell", "--preset", "nix-tools", project, "--", "-ec",
               'test "$DAM_PRESET" = nix-tools; opencode2 probe') == "fixture\n<probe>\n"
    # An unrelated, untrusted project file never supplies policy.
    (project / "untrusted.json").write_text('{"schema":1,"grants":["gh-token"]}')
    (presets / "linked.json").symlink_to(project / "untrusted.json")
    for name in ["untrusted", "linked", "../untrusted"]:
        run("shell", "--preset", name, project, "--", "-c", "exit 0", ok=False)

    config = presets / "review.json"
    (home / "input data").mkdir()
    (home / "input data/note").write_text("hello")
    (home / "output").mkdir()
    (home / "redirect").symlink_to(home / "input data")
    os.mkfifo(home / "pipe")
    for path in ["~/redirect", "~/redirect/note", "~/pipe", "~/missing", "~/.ssh", "~/../sibling"]:
        config.write_text(json.dumps({"schema": 1, "shares": [{"name": "bad", "path": path}]}))
        run("shell", "--preset", "review", project, "--", "-c", "exit 0", ok=False)
    config.write_text('{"schema":1,"grants":["nix"]}')
    run("shell", "--preset", "review", project, "--", "-c", "exit 0", exe=offline, ok=False)
    # Exercise both sources of fixed grants in a real, private agent shell.
    # The dummy GitHub config and the dummy token are separate permissions.
    config.write_text('{"schema":1,"private":true,"grants":["gh-config"]}')
    args = ["codex", "--shell", "--preset", "review", "--git"]
    run(*args, "--host-state", project, "--", "-c", "exit 0", ok=False)
    probe = '''
        test ! -e "$CODEX_HOME/auth.json"
        test -z "${OPENAI_API_KEY-}${GH_TOKEN-}${GITHUB_TOKEN-}"
        test "$(cat "$HOME/.gitconfig")" = fake
        test "$(cat "$HOME/.config/gh/hosts.yml")" = fake
        readlink /proc/self/ns/net
    '''
    host_net = os.readlink("/proc/self/ns/net")
    assert run(*args, "--no-network", project, "--", "-euc", probe).strip() != host_net
    assert run(*args, "--no-network=false", project, "--", "-euc", probe, exe=offline).strip() != host_net
    config.write_text('{"schema":1,"noNetwork":true,"grants":["gh-token"]}')
    run("codex", "--shell", "--private", "--preset", "review", project, "--", "-euc", '''
        test "$GH_TOKEN" = dummy
        test "$GITHUB_TOKEN" = dummy2
        test ! -e "$HOME/.config/gh/hosts.yml"
        test ! -e "$CODEX_HOME/auth.json"
        test -z "${OPENAI_API_KEY-}"
    ''')
    print("CLI and preset grants, private state and forced offline mode OK", flush=True)
    config.write_text(json.dumps({
        "schema": 1, "private": True, "noNetwork": True, "env": ["SAMPLE"], "packages": [str(fixture)],
        "shares": [{"name": "in", "path": "~/input data"},
                   {"name": "one", "path": "~/input data/note"},
                   {"name": "out", "path": "~/output", "writable": True}],
    }))
    run("shell", "--preset", "review", "--nix", project, "--", "-c", "exit 0", ok=False)
    probe = '''
        test "$DAM_PRESET" = review
        test -n "$SAMPLE"
        test -z "${GH_TOKEN-}"
        test ! -e "$HOME/input data"
        test "$(cat "$DAM_SHARES/in/note")" = hello
        test "$(cat "$DAM_SHARES/one")" = hello
        if (echo bad > "$DAM_SHARES/one") 2>/dev/null; then exit 1; fi
        if touch "$DAM_SHARES/in/file" 2>/dev/null; then exit 1; fi
        echo written > "$DAM_SHARES/out/result"
        test ! -e "$HOME/.local/bin/saved"
        touch preset-ready
        exec sleep 90
    '''
    proc = sp.Popen([dam, "shell", "--preset", "review", project, "--", "-euc", probe], env=env)
    try:
        eventually(lambda: (project / "preset-ready").exists() and listing())
        live, = listing()
        sid = live["id"]
        assert live["preset"] == "review" and live["noNetwork"] and live["private"]
        assert live["packages"] == [str(fixture)] and "rw out" in live["grants"]
        assert (home / "output/result").read_text() == "written\n"
        assert (home / "input data/note").read_text() == "hello"
        instance = home / ".local/state/dauda/instances" / sid
        config.unlink()
        assert (instance / "tool-0").resolve() == fixture
        assert json.dumps(env["SAMPLE"]) not in json.dumps(live)
        assert str(home / "input data") not in (instance / "session.json").read_text()
        joined = run("enter", sid, "--", "-ec", 'printf %s "$SAMPLE"; opencode2 joined')
        assert joined == env["SAMPLE"] + "fixture\n<joined>\n"
        run("stop", sid)
        proc.wait(timeout=10)
        assert not instance.exists()
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=10)
    print("Preset files, Nix tools, protected paths, share modes and live roots OK", flush=True)


def terminal(cmd, env):
    pid, fd = pty.fork()
    if pid == 0:
        os.execve(cmd[0], cmd, env)
    out = b""
    try:
        while select.select([fd], [], [], 10)[0]:
            try:
                data = os.read(fd, 8192)
            except OSError:
                break
            if not data:
                break
            out += data
        else:
            os.kill(pid, 9)
            raise TimeoutError(out)
    finally:
        os.close(fd)
        _, status = os.waitpid(pid, 0)
    assert status == 0, out
    return out.replace(b"\r\n", b"\n").decode()


def codex_rpc(dam, env, project, listing, run):
    """Use a disposable history and no external network or model calls."""
    cli = [dam, "codex", "--private", "--no-network"]
    init = {"id": 1, "method": "initialize", "params": {
        "clientInfo": {"name": "dauda_test", "version": "1.0.0"},
    }}
    ack = {"method": "initialized"}
    query = {"id": 2, "method": "thread/list", "params": {"limit": 1}}
    with sp.Popen([*cli, "--stdio", project], env=env, text=True, stdin=sp.PIPE,
                  stdout=sp.PIPE) as proc:
        # The server can emit notifications between replies. Closing stdin on
        # the first readable byte may cancel a request that is still in flight.
        pending = b""

        def response(request_id):
            nonlocal pending
            deadline = time.monotonic() + 20
            while time.monotonic() < deadline:
                if b"\n" not in pending:
                    wait = max(0, deadline - time.monotonic())
                    if not select.select([proc.stdout], [], [], wait)[0]:
                        break
                    data = os.read(proc.stdout.fileno(), 65536)
                    if not data:
                        raise RuntimeError(f"EOF waiting for Codex response {request_id}")
                    pending += data
                    continue
                line, pending = pending.split(b"\n", 1)
                msg = json.loads(line)
                if msg.get("id") == request_id:
                    assert "result" in msg, msg
                    return msg["result"]
            raise TimeoutError(f"missing Codex response {request_id}")

        try:
            proc.stdin.write(json.dumps(init) + "\n")
            proc.stdin.flush()
            assert response(1)["platformOs"] == "linux"
            proc.stdin.write(json.dumps(ack) + "\n" + json.dumps(query) + "\n")
            proc.stdin.flush()
            assert response(2)["data"] == []
            proc.communicate(timeout=20)
            assert proc.returncode == 0
        finally:
            if proc.poll() is None:
                proc.kill()
    presets = Path(env["HOME"]) / ".config/dauda/presets"
    presets.mkdir(parents=True, exist_ok=True)
    (presets / "rpc.json").write_text(json.dumps({
        "schema": 1,
        "shares": [{"name": "note", "path": str(project.parent / "sibling")}],
    }))
    with sp.Popen([*cli, "--server", "--preset", "rpc", project], env=env) as proc:
        try:
            info = eventually(lambda: next((s for s in listing() if s.get("endpoint")), None))
            url = run("endpoint", info["id"]).strip()
            assert url == info["endpoint"] and url.startswith("unix:///")
            path = Path(url.removeprefix("unix://"))
            assert path.is_socket() and not path.is_symlink()
            assert not path.parent.stat().st_mode & 0o077
            assert info["preset"] == "rpc"
            run("enter", info["id"], "--", "-ec", 'test -f "$DAM_SHARES/note"')
            with unix_connect(path=str(path), open_timeout=10) as ws:
                ws.send(json.dumps(init))
                assert "result" in json.loads(ws.recv(timeout=10))
                ws.send(json.dumps(ack))
                ws.send(json.dumps(query))
                for _ in range(20):
                    msg = json.loads(ws.recv(timeout=10))
                    if msg.get("id") == 2:
                        assert msg["result"]["data"] == []
                        break
                else:
                    raise RuntimeError("missing thread/list response")
            run("stop", info["id"])
            proc.wait(timeout=5)
            assert not path.exists()
        finally:
            if proc.poll() is None:
                proc.terminate()
    print("Codex stdio and Unix socket OK", flush=True)


def smoke(tmp):
    project = tmp / "test project"
    home = tmp / "home"
    for d in (home, project, home / ".ssh", home / ".codex", home / ".claude"):
        d.mkdir()
    for f in (".ssh/id_test", ".codex/auth.json", ".claude/marker", ".claude.json", "secret"):
        (home / f).write_text("{}")
    (tmp / "sibling").touch()
    (project / "out").symlink_to(tmp / "sibling")
    env = dict(HOME=str(home), PATH="/bin", USER="test", TERM="xterm-256color",
               SECRET="hidden", GH_TOKEN="dummy", GITHUB_TOKEN="dummy2",
               ANTHROPIC_API_KEY="fake-claude", OPENAI_API_KEY="fake-codex",
               SSH_AUTH_SOCK="/tmp/absent", SAMPLE="multi line\nwith spaces & $PATH")
    system = sp.check_output(["nix", "eval", "--impure", "--raw", "--expr",
                              "builtins.currentSystem"], text=True)
    launcher, compat, offline, fixture = build(
        "dam", "compat", "no-network", f"checks.{system}.fixture"
    )
    dam = Path(sys.argv[1]).absolute() if len(sys.argv) > 1 else launcher / "bin/dam"
    agents = ["claude", "opencode", "opencode2", "codex"]
    packages = dict(zip(agents, build("claude-code", *agents[1:]), strict=True))

    def run(*args, exe=dam, ok=True, expect=0):
        result = sp.run([exe, *args], env=env, text=True, capture_output=True,
                        timeout=40, cwd=project)
        if ok:
            assert result.returncode == expect, (args, result)
        else:
            assert result.returncode != 0, args
        return result.stdout

    def listing():
        return json.loads(run("list", "--json"))

    def shell(cmd, *opts, agent="shell", exe=dam):
        return run(agent, "--shell", *opts, project, "--", "-euc", cmd, exe=exe)

    run("doctor")
    for agent in agents:
        store = packages[agent]
        art = json.loads(run("update", agent, "--from", store, "--json"))
        assert art == {"schema": 1, "storePath": str(store), "executable": "bin/" + agent}
        version = run(agent, "--private", "--no-network", project, "--", "--version")
        assert version.strip()
        print(agent, version.strip(), flush=True)
        if agent in ("opencode", "opencode2") and version.startswith("opencode v2."):
            server = json.loads(run(agent, "--private", "--no-network", project,
                                    "--", "api", "server.info"))
            assert server["version"] == version.strip().removeprefix("opencode v")
        assert run("--private", "--no-network", project, "--version",
                   exe=compat / "bin" / (agent + "-sandbox")) == version

    network = os.readlink("/proc/self/ns/net")
    assert shell("readlink /proc/self/ns/net").strip() == network
    assert shell("readlink /proc/self/ns/net", "--no-network").strip() != network
    assert shell("readlink /proc/self/ns/net", exe=offline / "bin/dam").strip() != network
    shell("""
        test "$PWD" = "$DAM_PROJECT"
        test ! -e ../sibling && test ! -e out
        test ! -e "$HOME/secret"
        test ! -e "$HOME/.ssh/id_test"
        test ! -e "$HOME/.claude" && test ! -e "$HOME/.codex"
        test ! -e /nix/var/nix/daemon-socket/socket
        test ! -e /run/dbus/system_bus_socket
        test ! -e "$XDG_RUNTIME_DIR/bus"
        test -z "${SECRET-}${OPENAI_API_KEY-}${ANTHROPIC_API_KEY-}"
        test -z "${GITHUB_TOKEN-}${GH_TOKEN-}${SSH_AUTH_SOCK-}"
        test -r "$SSL_CERT_FILE"
        test "$(awk '$5 == "/nix/store" {print substr($6,1,2)}' /proc/self/mountinfo)" = ro
        test "$(awk '/NoNewPrivs/{print $2}' /proc/self/status)" = 1
        touch marker "$HOME/transient" "$HOME/.local/bin/saved"
        for t in bash sed awk find git gh ssh rg jq bwrap nix tmux; do command -v "$t"; done
    """, "--no-network")
    assert (project / "marker").is_file()
    assert not (home / "transient").exists()
    shell('test -e "$HOME/.local/bin/saved"; test ! -e "$HOME/transient"')
    assert shell('printf %s "$SAMPLE"', "--env", "SAMPLE") == env["SAMPLE"]
    shell('test "$GH_TOKEN" = dummy; test "$GITHUB_TOKEN" = dummy2', "--gh-token")
    # Never attach the developer's actual desktop, credentials or SSH agent.
    runtime = tmp / "runtime"
    (runtime / "pulse").mkdir(parents=True)
    for file in (".gitconfig", ".config/git/config", ".config/gh/hosts.yml", ".ssh/known_hosts"):
        path = home / file
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("fake")
    with ExitStack() as stack:
        for name in ("pipewire-0", "pulse/native", "wayland-2", "ssh-agent"):
            sock = stack.enter_context(socket.socket(socket.AF_UNIX, socket.SOCK_STREAM))
            sock.bind(str(runtime / name))
        env.update(XDG_RUNTIME_DIR=str(runtime), WAYLAND_DISPLAY="wayland-2",
                   SSH_AUTH_SOCK=str(runtime / "ssh-agent"))
        shell('test -z "${WAYLAND_DISPLAY-}${SSH_AUTH_SOCK-}"; '
              'test ! -e "$HOME/.gitconfig"; test ! -e "$HOME/.config/gh/hosts.yml"; '
              'test ! -e "$XDG_RUNTIME_DIR/pipewire-0"')
        shell("""
            test -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY"
            test -S "$XDG_RUNTIME_DIR/pulse/native"
            test -S "$XDG_RUNTIME_DIR/pipewire-0"
            test -S "$SSH_AUTH_SOCK"
            test ! -e "$HOME/.ssh/id_test"
            for f in .gitconfig .config/git/config .config/gh/hosts.yml .ssh/known_hosts; do
                test "$(cat "$HOME/$f")" = fake
                if (echo changed > "$HOME/$f") 2>/dev/null; then exit 1; fi
            done
        """, "--display", "--audio", "--ssh-agent", "--gh-config", "--git")
        # All agents use the same bundle. Only use synthetic host services.
        for agent in agents:
            shell("""
                test -S "$SSH_AUTH_SOCK"
                test -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY"
                test -S "$XDG_RUNTIME_DIR/pipewire-0"
                test -f "$HOME/.gitconfig" && test -f "$HOME/.config/gh/hosts.yml"
                test ! -e /nix/var/nix/daemon-socket/socket
                test ! -e /dev/dri && test ! -e "$HOME/.ssh/id_test"
                test -z "${GH_TOKEN-}${GITHUB_TOKEN-}${SECRET-}"
            """, "--workstation", "--no-nix", "--no-gpu", agent=agent)
        shell("""
            test -f "$HOME/.gitconfig"
            test ! -e "$HOME/.config/gh/hosts.yml"
            test -z "${WAYLAND_DISPLAY-}${SSH_AUTH_SOCK-}"
            test ! -e "$XDG_RUNTIME_DIR/pipewire-0" && test ! -e /dev/dri
        """, "--no-gh-config", "--workstation", "--no-network", "--no-gpu", agent="opencode2")
        shell("""
            test -f "$HOME/.config/gh/hosts.yml"
            test ! -e "$HOME/.gitconfig" && test ! -e /dev/dri
            test -z "${SSH_AUTH_SOCK-}${WAYLAND_DISPLAY-}"
            test ! -e "$XDG_RUNTIME_DIR/pipewire-0"
        """, "--workstation", "--no-display", "--no-ssh-agent", "--no-nix", "--no-audio",
              "--no-gpu", "--no-git", agent="codex")
    env.pop("WAYLAND_DISPLAY")
    env.pop("SSH_AUTH_SOCK")
    env.pop("XDG_RUNTIME_DIR")
    shell('test -z "${WAYLAND_DISPLAY-}${SSH_AUTH_SOCK-}" && test -f "$HOME/.gitconfig"',
          "--workstation", "--no-gpu", "--no-nix", agent="claude")
    run("claude", "--workstation", "--ssh-agent", "--no-nix", "--no-gpu", "--shell",
        project, "--", "-c", "exit 0", ok=False)
    print("Workstation grants, per-service opt-outs and headless startup OK", flush=True)
    shell('test ! -e "$HOME/.codex"; test -e "$HOME/.claude/marker"; '
          'test "$ANTHROPIC_API_KEY" = fake-claude; test -z "${OPENAI_API_KEY-}"; '
          'test "$DISABLE_UPDATES" = 1; test "$FORCE_AUTOUPDATE_PLUGINS" = 0; '
          'echo new > .new; cp .new "$HOME/copied"; mv "$HOME/copied" "$HOME/.claude.json"; '
          'touch "$HOME/.claude/added"', agent="claude")
    assert (home / ".claude/added").is_file() and (home / ".claude.json").read_text() == "{}"
    shell('test ! -e "$HOME/.claude/marker"; test ! -e "$HOME/.claude.json"; '
          'test -z "${ANTHROPIC_API_KEY-}"; touch "$HOME/.claude/private"', "--private", agent="claude")
    assert not (home / ".claude/private").exists()
    shell('test -e "$HOME/.claude/private"', "--private", agent="claude")
    shell("""
        test "$CLAUDE_CONFIG_DIR" = "$HOME/.claude"
        echo private > "$CLAUDE_CONFIG_DIR/tmp"
        mv "$CLAUDE_CONFIG_DIR/tmp" "$CLAUDE_CONFIG_DIR/.claude.json"
    """, "--no-shared", agent="claude")
    shell('test "$(cat "$CLAUDE_CONFIG_DIR/.claude.json")" = private',
          "--private", agent="claude")
    assert (home / ".claude.json").read_text() == "{}"
    assert not (home / ".claude/.claude.json").exists()
    alt = home / "alternate"
    alt.mkdir()
    (alt / ".claude.json").write_text("different")
    env["CLAUDE_CONFIG_DIR"] = str(alt)
    shell('test "$(cat "$CLAUDE_CONFIG_DIR/.claude.json")" = different; '
          'test ! -e "$HOME/.claude.json"; test ! -e "$HOME/.claude/marker"',
          "--shared", agent="claude")
    env.pop("CLAUDE_CONFIG_DIR")
    shell('test -e "$CODEX_HOME/auth.json"; test ! -e "$HOME/.claude"; '
          'test "$OPENAI_API_KEY" = fake-codex', agent="codex")
    for flags in (["--no-provider-env", "--shared"], ["--no-shared", "--agent-state"]):
        shell('test -e "$CODEX_HOME/auth.json"; test -z "${OPENAI_API_KEY-}"',
              *flags, agent="codex")
    for flags in (["--no-agent-state"], ["--no-shared", "--provider-env"]):
        shell('test ! -e "$CODEX_HOME/auth.json"; test "$OPENAI_API_KEY" = fake-codex',
              *flags, agent="codex")
    run("codex", "--no-shared", "--shell", project, "--", "-ec",
        'test ! -e "$CODEX_HOME/auth.json"; test -z "${OPENAI_API_KEY-}"')
    proc = sp.Popen([dam, "codex", "--no-provider-env", "--shell", project, "--", "-ec",
                     "touch credentials-ready; exec sleep 60"], env=env)
    try:
        eventually(lambda: (project / "credentials-ready").exists() and listing())
        instance, = listing()
        assert not instance["private"] and not instance["providerEnv"]
        assert "fake-codex" not in json.dumps(instance)
        run("codex", "--shell", project, "--", "-c", "true", ok=False)
        run("codex", "--enter", "--shared", project, "--", "-c", "true", ok=False)
        run("codex", "--shell", "--no-provider-env", project, "--", "-ec",
            'test -z "${OPENAI_API_KEY-}"')
        run("stop", instance["id"])
        proc.wait(timeout=5)
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=5)
    print("Independent agent directory and provider environment, entry checks OK", flush=True)
    for a in ("opencode", "opencode2"):
        shell('test "$OPENCODE_DISABLE_AUTOUPDATE" = true; '
              'touch "$XDG_DATA_HOME/opencode/login" "$XDG_CONFIG_HOME/opencode/config"', agent=a)
        assert (home / ".local/share/opencode/login").is_file()
        assert (home / ".config/opencode/config").is_file()
    run("shell", "--no-network", "--nix", project, ok=False)
    run("shell", home, ok=False)
    run("shell", "--", "-c", "exit 37", expect=37)
    print("sandbox boundaries and credential selection OK", flush=True)
    preset_checks(tmp, dam, env, project, run, listing, fixture,
                  build(f"checks.{system}.preset")[0], offline / "bin/dam")

    run("update", "opencode2", "--profile", "test", "--from", fixture)
    link = tmp / "root"
    old = json.loads(run("realize", "opencode2", "--profile", "test",
                         "--json", "--out-link", link))
    assert link.resolve() == fixture and old["storePath"] == str(fixture)
    run("realize", "opencode2", "--profile", "test", "--out-link", link, ok=False)
    run("update", "opencode2", "--profile", "test", "--from", packages["codex"], ok=False)
    opts = ["opencode2", "--profile", "test", "--no-network", "--private"]
    argv = ["a b", "a;b", "''", "", "$(touch BAD)", "--foo"]
    expected = "fixture\n" + "".join("<" + a + ">\n" for a in argv)
    assert run(*opts, project, "--", *argv) == expected
    assert terminal([dam, *opts, project, "--", *argv], env) == expected
    assert not (project / "BAD").exists()
    assert json.loads(run("realize", "opencode2", "--json"))["storePath"] == str(packages["opencode2"])
    proc = sp.Popen([dam, *opts, "--shell", project, "--", "-c",
                     "touch /tmp/shared ready; exec sleep 60"], env=env)
    try:
        eventually(lambda: (project / "ready").exists())
        live, = listing()
        sid = live["id"]
        assert live["artifact"] == old and live["status"] == "current"
        run("enter", sid, "--", "-ec", 'test -e /tmp/shared; test "$DAM_PROFILE" = test')
        run(*opts, "--new", "--shell", project, "--", "-c", "test ! -e /tmp/shared")
        run("update", "opencode2", "--profile", "test", "--from", packages["opencode2"])
        assert listing()[0]["status"] == "renewal available"
        assert run(*opts, project, "--", *argv) == expected
        assert "2." in run(*opts, "--new", project, "--", "--version")
        run("rollback", "opencode2", "--profile", "test")
        assert listing()[0]["status"] == "current"
        selection = home / ".local/state/dauda/profiles/test/opencode2/selection.json"
        assert json.loads(selection.read_text())["Hold"]
        run("update", "opencode2", "--profile", "test", "--from", fixture)
        assert not json.loads(selection.read_text())["Hold"]
        run("stop", sid)
        proc.wait(timeout=5)
        assert not listing()
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=5)
    print("profiles, GC roots, argv, live join, update and rollback OK", flush=True)
    codex_rpc(dam, env, project, listing, run)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(dir=Path.home(), prefix=".dam-test-") as directory:
        smoke(Path(directory))
