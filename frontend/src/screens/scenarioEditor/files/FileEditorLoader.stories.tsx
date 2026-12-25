import type { Meta, StoryObj } from '@storybook/react';
import { FileEditorLoader } from './FileEditorLoader';
import { SAMPLE_CONTENTS, SAMPLE_FILES } from './sampleFiles';
import type { ScenarioFile } from './types';

const PLANT: ScenarioFile = SAMPLE_FILES.find((f) => f.path === 'files/plc/plant.py') ?? {
  path: 'files/plc/plant.py',
  size: 0,
};
const noop = () => undefined;

const meta = {
  title: 'Screens/Scenario editor/File editor loader',
  component: FileEditorLoader,
  args: {
    file: PLANT,
    readFile: () => Promise.resolve(SAMPLE_CONTENTS[PLANT.path] ?? ''),
    onClose: noop,
    onSave: noop,
  },
} satisfies Meta<typeof FileEditorLoader>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The text arrived: the editor as it always opens. */
export const Ready: Story = {};

/** The text is on its way: the dialog with the path, then a skeleton after a second. */
export const Loading: Story = { args: { readFile: () => new Promise<string>(noop) } };

/** The text could not be read: the reason and Retry, inside the dialog. */
export const Failed: Story = {
  args: { readFile: () => Promise.reject(new Error('The Heracles backend is not reachable.')) },
};
