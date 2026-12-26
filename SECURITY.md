# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security vulnerability. Report it privately through GitHub:
on the repository's **Security** tab, choose **Report a vulnerability**. Include the affected component,
the steps to reproduce it, and its impact.

We will acknowledge the report as soon as we can, keep you informed while we work on a fix, and credit you
in the fix unless you prefer otherwise.

## Supported versions

Heracles has no releases yet. Security fixes go to the `main` branch.

## Scope and known limits

Heracles runs the nodes of a scenario as containers and virtual machines on one host. When you assess a
report, keep in mind these documented limits, which are design choices rather than vulnerabilities:

- **Shared kernel.** The containers of a scenario share the host kernel. Run experiments with untrusted
  software, including AI agents, on a dedicated host or virtual machine.
- **Capabilities of the nodes.** A node starts without any Linux capability but those its kind needs, those the
  scenario adds, and `NET_RAW` when it speaks GOOSE, which goes through raw sockets.
- **No isolation between scenarios.** Scenarios running on the same host are not isolated from each other.
  For example, a node with Internet access may reach the subnet of another scenario.
- **Host folders.** A scenario reaches the folders of the host under `deployment.bind_mount_allowlist`, which is
  empty by default, and never those of Heracles itself. A node writes one of them only where its bind says `:rw`.
  Links are followed before the check, but a Heracles that runs in a container sees only its home: list only folders
  whose links you trust.
- **Privileged control plane.** The control plane manages containers through the host's Docker daemon,
  which gives it administrative control over the host. Scenario nodes have no access to it.
- **No authentication.** Whoever can open the API's port controls Heracles. It listens only on the
  loopback address unless you change it. It refuses the requests of other web pages open in your browser,
  also when a page makes its own name resolve to your machine.

A way for a scenario node, a scenario file, an AI agent or a web page to escape these limits, for example
by reaching the host, the Docker daemon or the control plane, is in scope.
