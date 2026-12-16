import type { Meta, StoryObj } from '@storybook/react';
import { CodeBlock } from './CodeBlock';

const meta = {
  title: 'Data/CodeBlock',
  component: CodeBlock,
  args: {
    code: 'nodes:\n  - name: plc-1\n    type: openplc\n  - name: hmi-1\n    type: scada-lts',
  },
} satisfies Meta<typeof CodeBlock>;

export default meta;
type Story = StoryObj<typeof meta>;

/** No language: the text as it is. */
export const Code: Story = { args: { caption: 'notes.txt' } };

/** Commands to paste in a terminal: the caption says so and comments read as secondary text. */
export const Shell: Story = {
  args: {
    variant: 'shell',
    code: '# Enable VT-x or AMD-V in the BIOS, then:\nsudo modprobe kvm_intel',
  },
};

/** A line longer than the block scrolls sideways inside it, never the page. */
export const LongLine: Story = {
  args: {
    variant: 'shell',
    code: 'sudo setcap cap_net_admin,cap_net_raw,cap_sys_admin,cap_sys_ptrace+ep "$(command -v heracles)" && heracles --config ~/.heracles/config.toml',
  },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '28rem' }}>
        <S />
      </div>
    ),
  ],
};

/** Capped at five lines: the rest scrolls inside the block. */
export const Capped: Story = {
  args: {
    maxLines: 5,
    caption: 'deploy.log',
    code: Array.from({ length: 14 }, (_, i) => `step ${String(i + 1)}: done`).join('\n'),
  },
};

/** No caption given: the code variant says Code. */
export const NoCaption: Story = { args: { code: 'heracles --version' } };

/** A long caption wraps beside Copy. */
export const LongCaption: Story = {
  args: { caption: 'scenarios/dam-testbed/nodes/plc-spillway-gate-controller/openplc/program.st' },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '24rem' }}>
        <S />
      </div>
    ),
  ],
};

/** A node type file, as My Nodes shows it. */
export const Yaml: Story = {
  args: {
    language: 'yaml',
    caption: '~/.heracles/nodes/custom/caldera.yaml',
    code: '# A custom node type\nid: caldera\nname: "MITRE Caldera"\ncategory: attack\nimage: ghcr.io/heracles/caldera:5.1\nports:\n  - 8888\nprivileged: false',
  },
};

export const ShellLanguage: Story = {
  args: {
    language: 'shell',
    code: '# Load the CAN modules, then check them\nfor m in can can_raw vcan; do sudo modprobe "$m"; done\nlsmod | grep -E "^(can|vcan)" && echo "ready: $HOME"',
  },
};

export const Json: Story = {
  args: {
    language: 'json',
    code: '{\n  "id": "plc-1",\n  "running": true,\n  "ports": [502, 44818],\n  "image": null\n}',
  },
};

export const Toml: Story = {
  args: {
    language: 'toml',
    caption: 'config.toml',
    code: '# Where the API listens\n[api]\naddress = "127.0.0.1:8090"\n\n[host_usage]\nsample_window = "1s"\nenabled = true',
  },
};

export const Ini: Story = {
  args: {
    language: 'ini',
    code: '; systemd unit\n[Service]\nExecStart=/usr/local/bin/heracles\nRestart=on-failure',
  },
};

export const Python: Story = {
  args: {
    language: 'python',
    code: 'from heracles import Client\n\n# Read one observed run\ndef summary(run_id: str) -> dict:\n    client = Client("http://127.0.0.1:8090")\n    return client.runs.get(run_id, limit=10)',
  },
};

export const Go: Story = {
  args: {
    language: 'go',
    code: 'package main\n\nimport "fmt"\n\n// main prints the version.\nfunc main() {\n\tfmt.Println("heracles", 1.26)\n}',
  },
};

export const Dockerfile: Story = {
  args: {
    language: 'dockerfile',
    code: '# Runner image\nFROM debian:13-slim\nARG PYTHON_VERSION=3.14\nRUN apt-get update && apt-get install -y frr\nENTRYPOINT ["/usr/bin/frr"]',
  },
};

export const Diff: Story = {
  args: {
    language: 'diff',
    code: '--- a/config.toml\n+++ b/config.toml\n@@ -1,3 +1,3 @@\n [api]\n-address = "0.0.0.0:8090"\n+address = "127.0.0.1:8090"',
  },
};

/** Colored lines longer than the block scroll sideways inside it. */
export const LongColoredLines: Story = {
  args: {
    language: 'yaml',
    code: 'description: "A node type whose description is long enough to run well past the right edge of any code block on screen"\nenv:\n  HERACLES_OBSERVER_ENDPOINT: "http://observer.heracles.internal:8090/api/v1/observe?scenario=dam-testbed&node=plc-spillway"',
  },
  decorators: [
    (S) => (
      <div style={{ maxWidth: '28rem' }}>
        <S />
      </div>
    ),
  ],
};

/** Every language at once, to compare the colors side by side. */
export const AllLanguages: Story = {
  render: () => (
    <div
      style={{
        display: 'grid',
        gap: 'var(--space-3)',
        gridTemplateColumns: 'repeat(auto-fit, minmax(20rem, 1fr))',
      }}
    >
      {[Yaml, ShellLanguage, Json, Toml, Ini, Python, Go, Dockerfile, Diff].map((s, i) => (
        <CodeBlock key={i} code={s.args?.code ?? ''} language={s.args?.language} caption={s.args?.caption} />
      ))}
    </div>
  ),
};
