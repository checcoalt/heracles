import type { Meta, StoryObj } from '@storybook/react';
import { useEffect, useState } from 'react';
import { userEvent, within } from 'storybook/test';
import { FileEditorDialog } from './FileEditorDialog';
import { SAMPLE_CONTENTS, SAMPLE_FILES } from './sampleFiles';
import type { ScenarioFile } from './types';

const PLANT: ScenarioFile = SAMPLE_FILES.find((f) => f.path === 'plc/plant.py') ?? {
  path: 'plc/plant.py',
  size: 0,
};
const TEXT = SAMPLE_CONTENTS[PLANT.path] ?? '';
const noop = () => undefined;

/** A version of plant.py saved by someone else while the dialog was open. */
const OTHER = TEXT.replace('INFLOW_MAX = 0.025', 'INFLOW_MAX = 0.03');

/** Opens on plant.py, which is then saved elsewhere; Reload clears the flag, as the screen does. */
function ChangedElsewhereDemo() {
  const [content, setContent] = useState(TEXT);
  const [changed, setChanged] = useState(false);
  useEffect(() => {
    const t = window.setTimeout(() => {
      setContent(OTHER);
      setChanged(true);
    }, 0);
    return () => {
      window.clearTimeout(t);
    };
  }, []);
  return (
    <FileEditorDialog
      file={PLANT}
      content={content}
      changedElsewhere={changed}
      onReload={() => {
        setChanged(false);
      }}
      onClose={noop}
      onSave={() => {
        setChanged(false);
      }}
    />
  );
}

const meta = {
  title: 'Screens/Scenario editor/File editor',
  component: FileEditorDialog,
  args: { file: PLANT, content: TEXT, onClose: noop, onSave: noop },
} satisfies Meta<typeof FileEditorDialog>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Just opened: the path, Python, its size and its user, the code with line numbers. */
export const Clean: Story = {};

/** An edit not saved yet: the dot after the path and "Unsaved edits"; Close asks to save. */
export const Unsaved: Story = {
  play: async ({ canvasElement }) => {
    const area = await within(canvasElement).findByRole('textbox', { name: PLANT.path });
    await userEvent.type(area, '# tuned');
  },
};

/** While the scenario is deployed the footer says when plant-1 sees the edit. */
export const Deployed: Story = { args: { deployed: true } };

/** Saved elsewhere since it opened: Reload or Keep editing, and Save waits for the choice. */
export const ChangedElsewhere: Story = { render: () => <ChangedElsewhereDemo /> };
