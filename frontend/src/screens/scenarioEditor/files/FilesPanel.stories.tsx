import type { Decorator, Meta, StoryObj } from '@storybook/react';
import { fireEvent, userEvent, within } from 'storybook/test';
import { Pane } from '../../../components';
import { FilesPanel, type FilesPanelProps } from './FilesPanel';
import { SAMPLE_CONTENTS, SAMPLE_FILES, SAMPLE_FOLDERS, SAMPLE_UPLOAD_LIMIT } from './sampleFiles';
import { useLocalFiles } from './useLocalFiles';

const noop = () => undefined;

/** The panel inside the frame's Pane, at the width the editor gives it. */
const inPane: Decorator = (Story) => (
  <div style={{ display: 'flex', height: '40rem', width: '26rem' }}>
    <Pane title="Scenario files" onClose={noop}>
      <Story />
    </Pane>
  </div>
);

/** The panel on local state: every action works in the story. */
function Live(props: Partial<FilesPanelProps>) {
  const local = useLocalFiles(props.files ?? SAMPLE_FILES, props.folders ?? SAMPLE_FOLDERS, SAMPLE_CONTENTS);
  return (
    <FilesPanel
      maxUploadBytes={SAMPLE_UPLOAD_LIMIT}
      onDownload={noop}
      onShowChange={noop}
      initial={{ open: ['files/plc', 'files/hmi'] }}
      {...props}
      {...local}
    />
  );
}

const meta = {
  title: 'Screens/Scenario editor/Files panel',
  component: FilesPanel,
  decorators: [inPane],
  args: {
    files: SAMPLE_FILES,
    readFile: () => Promise.resolve(''),
    onSave: noop,
    onUpload: noop,
    onCreateFile: noop,
    onCreateFolder: noop,
    onRename: noop,
    onDelete: noop,
    onUndoDelete: noop,
    onDownload: noop,
    onShowChange: noop,
  },
} satisfies Meta<typeof FilesPanel>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The tree with the nodes that use each file, sizes and Git letters; every action works. */
export const Default: Story = { render: () => <Live /> };

/** Filtered by "plc": the folders of the matches stay open, the footer counts the matches. */
export const Filtered: Story = { render: () => <Live initial={{ filter: 'plc' }} /> };

/** Renaming plant.py in place to a name its folder already has: the error under the field. */
export const RenamingWithError: Story = {
  render: () => <Live />,
  play: async ({ canvasElement }) => {
    const c = within(canvasElement);
    await userEvent.click(await c.findByText('plant.py'));
    await userEvent.keyboard('{F2}');
    const field = await c.findByRole('textbox', { name: 'New name for plant.py' });
    await userEvent.clear(field);
    await userEvent.type(field, 'plc1.st{Enter}');
  },
};

/** Two files from the computer dragged over plc/: the folder and the line above the tree say so. */
export const DropTarget: Story = {
  render: () => <Live />,
  play: async ({ canvasElement }) => {
    const c = within(canvasElement);
    const row = (await c.findByText('plc')).closest('.sc-files__row');
    if (!row) throw new Error('no plc row');
    await fireEvent.dragOver(row, {
      dataTransfer: {
        types: ['Files'],
        items: [{ kind: 'file' }, { kind: 'file' }],
        files: [],
        dropEffect: 'none',
      },
    });
  },
};

/** Delete on a file a node uses: the confirmation names the node and what stops working. */
export const DeleteConfirmation: Story = {
  render: () => <Live />,
  play: async ({ canvasElement }) => {
    const c = within(canvasElement);
    await userEvent.click(await c.findByText('plant.py'));
    await userEvent.keyboard('{Delete}');
  },
};

/** No files yet: what goes here and Upload files. */
export const Empty: Story = { render: () => <Live files={[]} folders={[]} /> };

/** Loading: the skeleton shows after a second. */
export const Loading: Story = { args: { loading: true } };

/** The listing failed: the cause and Retry. */
export const Failed: Story = {
  args: { error: 'The Heracles backend did not answer in 10 s.', onRetry: noop },
};
