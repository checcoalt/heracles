/** A guide-like page that uses every construct of the Markdown subset; for stories and tests. */
export const SAMPLE_MARKDOWN = `# Deploy and watch

Deploying turns a saved scenario into running containers, networks and buses on this host.

## What a deploy does

Heracles builds any node image that is **missing**, creates one network per link and bus, and starts
every node. See [the limits of a recording](recording.md#limits) and the
[Docker documentation](https://docs.docker.com).

1. Build the images the scenario needs.
2. Create the networks, Wi-Fi radios and CAN buses.
3. Start the nodes.

> [!WARNING]
> The first deploy takes minutes: building the runner images downloads their pinned inputs once.
> Later deploys reuse them.

## Follow the progress

The full log is saved as \`var/deploy.log\` in the scenario folder.

| Phase | Meaning |
| :--- | :--- |
| Deploying | A step is running; Cancel stops it at the current step. |
| Running | Every node started and its media are attached. |
| Failed | A step failed; the log names the node and the reason. |

### Change the build inputs

\`\`\`toml
[deployment.images.runner.build_args]
SWIG_VERSION = "4.5.1"
\`\`\`

\`\`\`sh
docker system df
\`\`\`

> Host problems, such as Docker not reachable, show in Diagnostics.

---

> [!TIP]
> Press / to search the guide.
`;
