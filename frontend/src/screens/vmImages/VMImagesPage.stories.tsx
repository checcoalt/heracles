import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { expect, userEvent, within } from 'storybook/test';
import { EMPTY_LIBRARY, KVM_FOUND, SAMPLE_LIBRARY, SAMPLE_USERS, sampleImageCalls } from './sampleImages';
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

/** Disks, kernels, USB images and three files that need work; Fix shows the command. */
export const Default: Story = {};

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
  args: {
    load: () => Promise.resolve({ ...SAMPLE_LIBRARY, diskFreeBytes: 9 * 1024 ** 3 }),
    checkKvm: () =>
      Promise.resolve({
        ...KVM_FOUND,
        status: 'warning',
        detail: '/dev/kvm: no such file or directory, so a vm node starts only with accel: emulated',
      }),
  },
};

/** A scenario that does not load may use any image: none is said to be unused. KVM is not verified. */
export const UseNotKnown: Story = {
  args: {
    loadUsers: () =>
      Promise.resolve([
        ...SAMPLE_USERS,
        { kind: 'scenario', id: 'old', name: 'old', images: [], loadError: 'parse scenario: line 4' },
      ]),
    checkKvm: () =>
      Promise.resolve({
        ...KVM_FOUND,
        status: 'info',
        detail: '/dev/kvm not verified: the image is not built',
      }),
  },
};

/** Uploads and deletions fail, to show how each reports it. */
export const ActionsFail: Story = {
  args: {
    upload: (): Promise<never> => Promise.reject(new Error('The server refused: the disk is full.')),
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

/** Only the files that need work, as Show them leaves the list. */
export const NeedsWork: Story = {
  play: async ({ canvasElement }) => {
    await userEvent.click(await within(canvasElement).findByRole('button', { name: 'Show them' }));
  },
};
