"""Exercise the real alternate-screen UI with an isolated tmux server and fake home."""
import json
import os
from pathlib import Path
import shutil
import subprocess as sp
import sys
import tempfile
import time

from smoke import build, eventually


def dashboard(tmp, dam, fixture, opencode):
    home, project = tmp / "home", tmp / "작은 프로젝트"
    home.mkdir()
    project.mkdir()
    env = dict(HOME=str(home), PATH=str(dam.parent) + ":/bin", USER="demo", TERM="xterm-256color")
    trial = ["--profile", "trial"]
    env_args = [f"{k}={v}" for k, v in env.items()]

    def run(*args):
        return sp.check_output([dam, *args], env=env, cwd=project, timeout=45, text=True)

    def pin(path):
        run("update", "opencode2", *trial, "--from", path)

    def listing():
        return json.loads(run("list", "--json"))

    def mux(*args, check=True):
        result = sp.run(["tmux", "-S", tmp / "tmux", "-f", "/dev/null", *args],
                        env={k: v for k, v in os.environ.items() if k != "TMUX"},
                        text=True, capture_output=True, timeout=10)
        if check and result.returncode:
            raise RuntimeError((args, result.stderr))
        return result.stdout

    def screen():
        return mux("capture-pane", "-pt", "test")

    def wait_for(needle, until=15):
        end = time.monotonic() + until
        while time.monotonic() < end:
            text = screen()
            if needle in text:
                return text
            time.sleep(0.05)
        raise AssertionError((needle, text))

    def keys(*args):
        mux("send-keys", "-t", "test", *args)

    def shell(command):
        # Wait until the foreground shell owns the terminal.
        wait_for("bash-")
        mux("send-keys", "-lt", "test", command + "; exit")
        keys("Enter")
        wait_for("Returned to the dashboard.")

    pin(fixture)
    # Test an actual alias with the same stub Nix package used by the UI.
    script = tmp / "startup"
    script.write_text('eval "$(dam aliases bash --profile trial --private --no-network opencode2)"\n'
                      "opencode2 run 'a b' '' -- --private\n")
    assert sp.check_output([shutil.which("bash"), "--norc", "-O", "expand_aliases", script],
                           env=env, cwd=project, text=True, timeout=30) == (
        "fixture\n<run>\n<a b>\n<>\n<-->\n<--private>\n"
    )
    assert not listing()
    proc = sp.Popen([dam, "opencode2", *trial, "--shell", "--no-network", "--private", project,
                     "--", "-ec", "touch /tmp/shared ready; exec sleep 240"], env=env)
    try:
        eventually(lambda: (project / "ready").exists())
        session, = listing()
        sid = session["id"]
        snap = run("dashboard", *trial)
        assert "trial" in snap and sid in snap and "\x1b" not in snap
        assert run("tui", "--once", "--profile", "other").count("unselected") == 4

        wrapper = """
            old=$(stty -g)
            "$@"
            code=$?
            test "$old" = "$(stty -g)" && echo "$code" > restored
            exec sleep 240
        """
        mux("new-session", "-ds", "test", "-x", "80", "-y", "24", "-c", project,
            shutil.which("bash"), "--norc", "-c", wrapper, "test",
            shutil.which("env"), "-i", *env_args, dam, "ui", *trial, project)
        first = wait_for(sid)
        assert "작은 프로젝트" in first and "Agent packages" in first and "private state" in first
        keys("Enter")
        shell('test -e /tmp/shared && echo "$DAM_INSTANCE" > joined')
        assert (project / "joined").read_text().strip() == sid
        keys("x")
        assert sid in wait_for("Stop session?")
        keys("Enter")
        wait_for("Instances")
        assert listing()[0]["id"] == sid

        presets = home / ".config/dauda/presets"
        presets.mkdir(parents=True)
        (presets / "broken.json").write_text('{"schema":2}')
        (presets / "review.json").write_text(json.dumps({
            "schema": 1, "private": True, "noNetwork": True,
            "grants": ["git"], "shares": [{"name": "note", "path": "~/note"}],
        }))
        (home / "note").write_text("hello")
        second = sp.Popen([dam, "opencode2", *trial, "--preset", "review", "--shell", project,
                           "--", "-ec", "touch ready2; exec sleep 120"], env=env)
        try:
            eventually(lambda: (project / "ready2").exists() and len(listing()) == 2)
            other, = [s for s in listing() if s["id"] != sid]
            assert other["artifact"] == session["artifact"]
            assert other["namespace"] != session["namespace"]
            second_id = other["id"]
            both = wait_for(second_id)
            assert sid in both and "2 live" in both and "review" in both and "LIVE" in both
            keys("v")
            assert second_id in wait_for("instance 1 of 2")
            keys("i")
            assert "ro note" in wait_for("Preset")
            keys("q", "v")
            assert sid in wait_for("instance 2 of 2")
            keys("2", "i")
            package = wait_for("Updates change")
            assert sid in package and second_id in package
            keys("q", "v", "x")
            assert second_id in wait_for("Stop session?")
            keys("y")
            second.wait(timeout=10)
            wait_for("1 live")
            assert listing()[0]["id"] == sid
        finally:
            if second.poll() is None:
                second.terminate()
                second.wait(timeout=10)

        # A sibling keeps privacy and network restrictions. Launch with a
        # reviewed preset, even if the config is edited during confirmation.
        keys("1", "n", "c")
        wait_for("Cannot launch")
        keys("y", "Right")
        assert "review" in wait_for("y start")
        (presets / "review.json").write_text('{"schema":1,"grants":["nix"]}')
        keys("y")
        eventually(lambda: len(listing()) == 2 and any(s.get("preset") == "review" for s in listing()))
        shell('test ! -e /tmp/shared && cat "$DAM_SHARES/note" > proof')
        assert (project / "proof").read_text() == "hello"
        assert len(listing()) == 1

        pin(opencode)
        wait_for("renewal available")
        keys("Tab", "b")
        assert "custom" in wait_for("Roll back package?")
        keys("n")
        wait_for("renewal available")
        keys("b", "y")
        wait_for("auto-upgrade paused")
        assert listing()[0]["status"] == "current"
        keys("u")
        wait_for("Update package?")
        keys("n")
        wait_for("Agent packages")
        keys("Enter")
        wait_for("New sandbox")
        keys("p", "o", "s")
        wait_for("Separate network namespace")
        keys("Enter")
        shell('test ! -e /tmp/shared && echo "$DAM_AGENT $DAM_PROFILE" > fresh')
        assert (project / "fresh").read_text().strip() == "opencode2 trial"
        assert len(listing()) == 1

        mux("resize-window", "-t", "test", "-x", "52", "-y", "14")
        keys("?")
        wait_for("Keyboard")
        keys("Down", "q")
        wait_for("Agent packages")
        mux("resize-window", "-t", "test", "-x", "120", "-y", "32")
        keys("1", "i")
        assert sid in wait_for("Started")
        keys("q", "x")
        wait_for("Stop session?")
        keys("y")
        proc.wait(timeout=10)
        wait_for("No live sessions")
        assert not listing()
        keys("q")
        eventually(lambda: (project / "restored").exists())
        assert (project / "restored").read_text().strip() == "0"
        print("Dashboard multi-instance navigation, preset review, entry, rollback, resize, stop and terminal restoration OK")
    finally:
        mux("kill-server", check=False)
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=10)


if __name__ == "__main__":
    system = sp.check_output(["nix", "eval", "--impure", "--raw", "--expr",
                              "builtins.currentSystem"], text=True)
    fixture, opencode = build(f"checks.{system}.fixture", "opencode2")
    executable = Path(sys.argv[1]).absolute() if len(sys.argv) > 1 else build("dam")[0] / "bin/dam"
    with tempfile.TemporaryDirectory(dir=Path.home(), prefix=".dam-ui-") as directory:
        dashboard(Path(directory), executable, fixture, opencode)
