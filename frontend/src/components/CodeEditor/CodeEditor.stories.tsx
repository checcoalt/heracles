import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import type { CodeLanguage } from '../CodeBlock';
import { CodeEditor, type CursorPosition } from './CodeEditor';

const PYTHON = `"""Plant model of stage 1: the raw water tank and its inlet valve."""
import math

TANK_AREA_M2 = 1.5  # cross section of the tank


def step(level: float, inflow: float, outflow: float, dt: float) -> float:
    """Advances the tank level by one step of dt seconds."""
    level += (inflow - outflow) * dt / TANK_AREA_M2
    return max(0.0, min(level, 1.2))
`;

const YAML = `name: plant-1
image: node-runner:latest
signals:
  - name: LIT101
    kind: analog
    period: 100ms
`;

/** The editor with its own state, and the caret position under it as an app shows it. */
function Editable({ initial, language }: { initial: string; language: CodeLanguage }) {
  const [value, setValue] = useState(initial);
  const [at, setAt] = useState<CursorPosition>({ line: 1, column: 1 });
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-2)', height: '24rem' }}>
      <CodeEditor
        label="plant.py"
        value={value}
        onChange={setValue}
        language={language}
        onCursorChange={setAt}
      />
      <p style={{ margin: 0 }}>
        Ln {at.line}, Col {at.column}
      </p>
    </div>
  );
}

const meta = {
  title: 'Forms/CodeEditor',
  component: CodeEditor,
  args: { label: 'plant.py', value: PYTHON, onChange: () => undefined, language: 'python' },
} satisfies Meta<typeof CodeEditor>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Python, colored while you type, with line numbers and the caret position. */
export const Python: Story = { render: () => <Editable initial={PYTHON} language="python" /> };

/** YAML, as in a node's configuration. */
export const Yaml: Story = { render: () => <Editable initial={YAML} language="yaml" /> };

/** Plain text: no colors, the numbers stay. */
export const Plain: Story = { render: () => <Editable initial={'line one\nline two\n'} language="plain" /> };

/** Read only: selectable and scrollable, not editable. */
export const ReadOnly: Story = { args: { readOnly: true } };
