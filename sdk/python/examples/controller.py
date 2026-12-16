"""An illustrative experiment controller built on the Heracles SDK.

Each iteration of the loop is one episode: deploy the scenario (a fresh run),
let the agents play for a fixed time, judge the outcome from the process twin,
tear the scenario down (which closes the run), and fetch the run's recorded
data for offline scoring. The judgement here is a placeholder: what an episode
is and how it is scored is entirely the experimenter's.

Run it against a backend with a scenario that declares a ``level`` signal:

    uv run python examples/controller.py --scenario plant-demo --episodes 3
"""

from __future__ import annotations

import argparse
import os
import sys
import time
from pathlib import Path

import heracles


def judge(level: float, limit: float) -> str:
    """Placeholder outcome: the attacker wins when the level left its bound."""
    return "attacker" if level > limit else "defender"


def info(text: str) -> None:
    """Print one ``[INFO]`` line, the tag dimmed on a terminal unless NO_COLOR is set."""
    dim = sys.stdout.isatty() and not os.environ.get("NO_COLOR")
    tag = "\033[2m[INFO]\033[0m" if dim else "[INFO]"
    print(f"  {tag} {text}")


def main() -> None:
    """Run the episodes and print each outcome with where its data landed."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", default="127.0.0.1:8080", help="backend host:port")
    parser.add_argument("--scenario", required=True, help="scenario to run each episode")
    parser.add_argument("--episodes", type=int, default=3, help="how many episodes")
    parser.add_argument("--play-seconds", type=float, default=60.0, help="episode length")
    parser.add_argument("--limit", type=float, default=0.9, help="placeholder level bound")
    parser.add_argument("--out", type=Path, default=Path("runs"), help="where to save runs")
    args = parser.parse_args()

    with heracles.connect(args.target) as h:
        scenario = h.scenario(args.scenario)
        for episode in range(args.episodes):
            with scenario.episode() as ep:
                time.sleep(args.play_seconds)
                level = ep.signal("level").value
            local = ep.run.download(args.out)
            winner = judge(level, args.limit)
            info(f"episode {episode} - run {ep.run_id}, winner {winner}, data in {local}")


if __name__ == "__main__":
    main()
