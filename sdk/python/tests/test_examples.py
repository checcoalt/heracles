"""Tests that run the example controllers, as scripts, against the fake backend."""

from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

from conftest import Backend

#: The SDK project's root.
PROJECT = Path(__file__).parent.parent


def run_example(name: str, *args: str) -> str:
    """Run one example script to completion and return what it printed."""
    env = {**os.environ, "PYTHONPATH": str(PROJECT / "src"), "NO_COLOR": "1"}
    done = subprocess.run(
        [sys.executable, str(PROJECT / "examples" / name), *args],
        env=env,
        capture_output=True,
        text=True,
        timeout=60,
        check=False,
    )
    assert done.returncode == 0, done.stderr
    return done.stdout


def test_controller_plays_and_downloads_each_episode(backend: Backend, tmp_path: Path) -> None:
    """The episode loop deploys, reads a signal, tears down and saves the run locally."""
    out = run_example(
        "controller.py",
        *("--target", backend.target, "--scenario", "demo", "--episodes", "1"),
        *("--play-seconds", "0", "--out", str(tmp_path)),
    )
    assert out == (
        f"  [INFO] episode 0 - run 20261007T120000Z, winner attacker,"
        f" data in {tmp_path / '20261007T120000Z'}\n"
    )
    assert (tmp_path / "20261007T120000Z" / "run.json").is_file()
    assert backend.control.destroyed == 1


def test_rl_controller_seeds_scores_and_persists_the_policy(
    backend: Backend, tmp_path: Path
) -> None:
    """The RL loop seeds a policy, credits the played strategy and saves the update."""
    state = tmp_path / "state.json"
    out = run_example(
        "rl_controller.py",
        *("--target", backend.target, "--scenario", "demo", "--actor-node", "attacker"),
        *("--episodes", "1", "--play-seconds", "0", "--state", str(state)),
    )
    assert out.startswith("  [INFO] episode 1 - action 1, reward 0.000, policy ")
    (write,) = backend.management.writes
    assert write.path == "files/attacker/policy.json"
    assert set(json.loads(write.content)) == {"strategy"}
    assert json.loads(state.read_text())["episodes"] == 1
