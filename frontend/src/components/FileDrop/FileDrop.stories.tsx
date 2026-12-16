import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { FileDrop } from './FileDrop';

const ARCHIVE = new File([new Uint8Array(3_200_000)], 'swat-stage1.tar.gz');

/** A FileDrop that keeps its own file. */
function Live({ initial = null, progress }: { initial?: File | null; progress?: number }) {
  const [file, setFile] = useState<File | null>(initial);
  return (
    <FileDrop
      label="Archive"
      accept={['.tar.gz', '.tgz']}
      maxBytes={512 * 1024 * 1024}
      file={file}
      onFile={setFile}
      {...(progress === undefined ? {} : { progress })}
    />
  );
}

const meta = {
  title: 'Forms/FileDrop',
  component: Live,
} satisfies Meta<typeof Live>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Empty: Story = {};

export const Chosen: Story = { args: { initial: ARCHIVE } };

export const Uploading: Story = { args: { initial: ARCHIVE, progress: 0.4 } };

/** An error from the form, such as submit without a file. */
export const Error: Story = {
  render: () => (
    <FileDrop
      label="Archive"
      accept={['.tar.gz', '.tgz']}
      file={null}
      onFile={() => undefined}
      error="Choose the archive to import."
    />
  ),
};
