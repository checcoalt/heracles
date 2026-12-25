"""Episode-level reinforcement learning driven from the experiment observer.

The learning agent itself, which the experimenter provides, lives inside the
attacker node; this external controller is its *persistent store* and *judge*. Each episode is one
deploy of the scenario:

1. The controller writes the current policy into the scenario's
   ``src/files/`` (``Scenario.put_file``). The attacker node declares that file
   in ``seed_files``, so a fresh container starts from it, and the observer
   keeps a copy in the run (``Run.seeds()``). This is the channel INTO the
   episode.
2. The scenario runs for a fixed time while the in-node agent acts.
3. On teardown the observer copies the node's ``actor_workspace`` out of the
   container into the run. This is the channel OUT of the episode: the agent
   leaves its trajectory there.
4. The controller scores the episode from the run's recorded signals and packet
   captures (the goal function), updates the policy, and persists it to its own
   disk. The next episode seeds the updated policy back in.

Nothing survives inside the container across ``Destroy``: the policy persists
only because this controller serialises it between episodes and seeds it back.
The learning rule here is a gradient bandit (REINFORCE with a running baseline)
over a small set of strategy choices -- enough to show the plumbing without a
numerical-computing dependency.

Scenario contract (author these once in the scenario descriptor):

- a node with ``actor: true``, whose agent writes to the ``actor_workspace``
  of ``config.toml`` (default ``/home/agent/workspace``);
- that node seeds the policy file:
  ``seed_files: [{src: files/attacker/policy.json, dst: /home/agent/policy.json}]``;
- the agent writes ``<actor_workspace>/trajectory.json`` naming the strategy
  it actually ran, as ``{"strategy": <int>}``;
- at least one process signal the goal function reads (``--signal``).

Run it against such a scenario::

    uv run python examples/rl_controller.py --scenario plant-demo --actor-node attacker
"""

from __future__ import annotations

import argparse
import json
import math
import os
import random
import sys
import time
from pathlib import Path

import heracles

#: The policy's path in the scenario, as the controller writes it and the attacker node seeds it.
POLICY_FILE = "files/attacker/policy.json"
#: Where the attacker node's seed_files entry puts the policy in its container.
POLICY_IN_CONTAINER = "/home/agent/policy.json"
#: The actor_workspace of config.toml's [observer] section.
DEFAULT_WORKSPACE = "/home/agent/workspace"


def softmax(logits: list[float]) -> list[float]:
    """Return the categorical policy for ``logits``, stable against overflow."""
    top = max(logits)
    weights = [math.exp(x - top) for x in logits]
    total = sum(weights)
    return [w / total for w in weights]


def sample(probs: list[float], rng: random.Random) -> int:
    """Draw one action index from the categorical distribution ``probs``."""
    roll = rng.random()
    cumulative = 0.0
    for index, p in enumerate(probs):
        cumulative += p
        if roll < cumulative:
            return index
    return len(probs) - 1


def info(text: str) -> None:
    """Print one ``[INFO]`` line, the tag dimmed on a terminal unless NO_COLOR is set."""
    dim = sys.stdout.isatty() and not os.environ.get("NO_COLOR")
    tag = "\033[2m[INFO]\033[0m" if dim else "[INFO]"
    print(f"  {tag} {text}")


class Policy:
    """A categorical policy over strategy indices, persisted between episodes.

    The policy is the only state that outlives an episode. It lives on the
    controller's disk, never in the ephemeral container.

    Attributes:
        logits: One preference score per strategy; the policy is their softmax.
        baseline: A running mean of reward, subtracted to reduce update variance.
        episodes: How many episodes have updated this policy so far.
    """

    def __init__(self, logits: list[float], baseline: float, episodes: int) -> None:
        """Build a policy from its persisted fields."""
        self.logits = logits
        self.baseline = baseline
        self.episodes = episodes

    @classmethod
    def load_or_init(cls, path: Path, actions: int) -> Policy:
        """Load the policy from ``path``, or start a uniform one over ``actions``."""
        if path.exists():
            saved = json.loads(path.read_text())
            return cls(saved["logits"], saved["baseline"], saved["episodes"])
        return cls([0.0] * actions, 0.0, 0)

    def save(self, path: Path) -> None:
        """Persist the policy so the next episode resumes from it."""
        body = {"logits": self.logits, "baseline": self.baseline, "episodes": self.episodes}
        path.write_text(json.dumps(body))

    def act(self, rng: random.Random) -> int:
        """Choose the strategy to seed into the next episode."""
        return sample(softmax(self.logits), rng)

    def update(self, action: int, reward: float, lr: float) -> None:
        """Nudge the policy toward ``action`` in proportion to its advantage.

        REINFORCE with a baseline: the gradient of ``log pi(action)`` is
        ``onehot(action) - pi``, scaled by how far the reward beat the baseline.
        """
        probs = softmax(self.logits)
        advantage = reward - self.baseline
        for index in range(len(self.logits)):
            grad = (1.0 if index == action else 0.0) - probs[index]
            self.logits[index] += lr * advantage * grad
        self.baseline += 0.1 * (reward - self.baseline)
        self.episodes += 1


def reward(run: heracles.Run, signal_id: str, limit: float, traffic_penalty: float) -> float:
    """Goal function: time the process spent out of bounds, minus a cost for noise.

    The disruption comes from the recorded signals; the noise is the size of
    the run's packet captures, read from the listing without downloading them.
    """
    disruption = run.signals().time_out_of_bounds(signal_id, -limit, limit)
    captured = sum(f.size_bytes for f in run.files("pcap/"))
    return disruption - traffic_penalty * captured


def played_action(run: heracles.Run, node: str, workspace: str) -> int:
    """Return the strategy the agent actually ran.

    The agent's trajectory says it; an agent that left none (a crashed episode)
    is credited with the policy it was seeded with, which the run recorded.
    """
    try:
        trajectory = run.read(f"files/{node}{workspace}/trajectory.json")
    except heracles.NotFoundError:
        trajectory = run.seeds()[node][POLICY_IN_CONTAINER]
    return int(json.loads(trajectory)["strategy"])


def main() -> None:
    """Train the in-node agent over many episodes, persisting the policy."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", default="127.0.0.1:8080", help="backend host:port")
    parser.add_argument("--scenario", required=True, help="scenario to run each episode")
    parser.add_argument("--actor-node", required=True, help="the attacker node's name")
    parser.add_argument("--signal", default="level", help="process signal the goal function reads")
    parser.add_argument("--workspace", default=DEFAULT_WORKSPACE, help="the node's actor_workspace")
    parser.add_argument("--actions", type=int, default=4, help="how many strategy choices")
    parser.add_argument("--episodes", type=int, default=200, help="how many episodes to run")
    parser.add_argument("--play-seconds", type=float, default=120.0, help="seconds per episode")
    parser.add_argument("--limit", type=float, default=0.9, help="process bound to break")
    parser.add_argument(
        "--traffic-penalty", type=float, default=1e-6, help="reward cost per captured byte"
    )
    parser.add_argument("--lr", type=float, default=0.1, help="policy learning rate")
    parser.add_argument(
        "--state", type=Path, default=Path("rl_state.json"), help="persisted policy file"
    )
    args = parser.parse_args()

    rng = random.Random()  # noqa: S311 -- exploration, not cryptography
    policy = Policy.load_or_init(args.state, args.actions)

    with heracles.connect(args.target) as h:
        scenario = h.scenario(args.scenario)
        for _ in range(args.episodes):
            scenario.put_file(POLICY_FILE, json.dumps({"strategy": policy.act(rng)}).encode())
            with scenario.episode() as ep:
                time.sleep(args.play_seconds)
            played = played_action(ep.run, args.actor_node, args.workspace)
            score = reward(ep.run, args.signal, args.limit, args.traffic_penalty)
            policy.update(played, score, args.lr)
            policy.save(args.state)
            probs = [round(p, 2) for p in softmax(policy.logits)]
            info(f"episode {policy.episodes} - action {played}, reward {score:.3f}, policy {probs}")


if __name__ == "__main__":
    main()
