import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { expect, userEvent, within } from 'storybook/test';
import { EMPTY_LIBRARY, SAMPLE_LIBRARY, sampleImageCalls } from './sampleImages';
import type { VMLibrary } from './types';
import { VMImagesPage } from './VMImagesPage';

const meta = {
  title: 'Screens/VM images/VMImagesPage',
  component: VMImagesPage,
  parameters: { layout: 'fullscreen' },
  // The page has no calls of its own: every story starts from the stand-in ones.
  args: sampleImageCalls(),
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/vm-images']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof VMImagesPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Disks, kernels, USB images and three files that need work; Convert shows the command. */
export const Default: Story = {};

/** With the planned ConvertVMImage: Convert runs on the host with its progress. */
export const WithConversion: Story = {
  args: {
    convert: async (_name, progress) => {
      for (let i = 1; i <= 20; i += 1) {
        await new Promise((r) => window.setTimeout(r, 250));
        progress(i / 20);
      }
    },
  },
};

/** The first listing has not come back yet. */
export const Loading: Story = { args: { load: () => new Promise<VMLibrary>(() => undefined) } };

/** Nothing uploaded yet. */
export const Empty: Story = { args: { load: () => Promise.resolve(EMPTY_LIBRARY) } };

/** The backend does not answer. */
export const Unreachable: Story = {
  args: { load: () => Promise.reject(new Error('the connection to 127.0.0.1:8080 was refused.')) },
};

/** A host without /dev/kvm, and a disk nearly full. */
export const NoKvmLowSpace: Story = {
  args: { load: () => Promise.resolve({ ...SAMPLE_LIBRARY, kvm: false, diskFreeBytes: 9 * 1024 ** 3 }) },
};

/** Uploads and deletions fail, to show how each reports it. */
export const ActionsFail: Story = {
  args: {
    upload: () => Promise.reject(new Error('The server refused: the disk is full.')),
    remove: () => Promise.reject(new Error('The file is open by a running qemu-runner.')),
  },
};

/** A refresh fails: the last listing stays, under a warning with Retry. */
export const RefreshFailed: Story = {
  args: {
    load: (() => {
      let calls = 0;
      return () => {
        calls += 1;
        return calls === 1
          ? Promise.resolve(SAMPLE_LIBRARY)
          : Promise.reject(new Error('The backend took too long to answer.'));
      };
    })(),
  },
  play: async ({ canvasElement }) => {
    const page = within(canvasElement);
    await userEvent.click(await page.findByRole('button', { name: 'Refresh' }));
    await expect(await page.findByText('Could not refresh.')).toBeTruthy();
  },
};

/** A conversion running: its progress above the list and the row busy. */
export const Converting: Story = {
  args: { convert: () => new Promise<void>(() => undefined) },
  play: async ({ canvasElement }) => {
    const page = within(canvasElement);
    const name = await page.findByText('opnsense-24.7.vmdk');
    const row = name.closest('li');
    if (!row) return;
    await userEvent.click(within(row).getByRole('button', { name: 'Convert' }));
    const dialog = within(canvasElement.ownerDocument.body).getByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Convert' }));
    await expect(await page.findByText('Converting opnsense-24.7.vmdk to qcow2')).toBeTruthy();
  },
};

/** Only the files that need work, as Show them leaves the list. */
export const NeedsWork: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Show them' }));
  },
};
