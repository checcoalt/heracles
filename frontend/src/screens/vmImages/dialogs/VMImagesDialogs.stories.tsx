import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { usageOf } from '../library';
import { SAMPLE_IMAGES, SAMPLE_USERS, sampleImageCalls } from '../sampleImages';
import type { VMImage } from '../types';
import { DeleteImageDialog } from './DeleteImageDialog';
import { FixDialog } from './FixDialog';
import { UploadDialog } from './UploadDialog';

const noop = () => undefined;
const started = () => Promise.resolve();
const { inspect } = sampleImageCalls();
const GIB = 1024 ** 3;

/** The sample image of that name. */
function image(name: string): VMImage {
  const i = SAMPLE_IMAGES.find((x) => x.name === name);
  if (!i) throw new Error(name);
  return i;
}

/** A file whose first bytes are `head`, named `name`. */
function file(name: string, head: readonly number[]): File {
  const b = new Uint8Array(64);
  b.set(head);
  return new File([b], name);
}

/** A qcow2 v3 header with a 40 GiB disk. */
function qcow2Head(): number[] {
  const b = new Uint8Array(40);
  const v = new DataView(b.buffer);
  v.setUint32(0, 0x514649fb);
  v.setUint32(4, 3);
  v.setBigUint64(24, 40n * BigInt(GIB));
  return [...b];
}

const meta = {
  title: 'Screens/VM images/Dialogs',
  parameters: { layout: 'fullscreen' },
  decorators: [
    (S) => (
      <MemoryRouter>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

/** Upload, opened from the header: no file yet. */
export const UploadEmpty: Story = {
  render: () => <UploadDialog open onClose={noop} maxBytes={16 * GIB} inspect={inspect} onUpload={started} />,
};

/** A qcow2 disk: its format, virtual size and role, and the name it gets. */
export const UploadUsable: Story = {
  render: () => (
    <UploadDialog
      open
      onClose={noop}
      initialFile={file('windows11-eng.qcow2', qcow2Head())}
      maxBytes={16 * GIB}
      inspect={inspect}
      onUpload={started}
    />
  ),
};

/** A VMware disk: the warning, the command that fixes it, and Upload anyway. */
export const UploadNotUsable: Story = {
  render: () => (
    <UploadDialog
      open
      onClose={noop}
      initialFile={file('opnsense-25.1.vmdk', [0x4b, 0x44, 0x4d, 0x56])}
      maxBytes={16 * GIB}
      inspect={inspect}
      onUpload={started}
    />
  ),
};

/** A file whose name is in the library already: Upload says why the backend refuses it. */
export const UploadNameTaken: Story = {
  render: () => (
    <UploadDialog
      open
      onClose={noop}
      initialFile={file('vyos-1.4.qcow2', qcow2Head())}
      maxBytes={16 * GIB}
      inspect={inspect}
      onUpload={() => Promise.reject(new Error('The library already has an image of this name.'))}
    />
  ),
};

/** Deleting an image that node types and a running scenario use: the list, and its name to type. */
export const DeleteUsed: Story = {
  render: () => (
    <DeleteImageDialog
      open
      onClose={noop}
      image={image('windows10-hmi.qcow2')}
      use={usageOf('windows10-hmi.qcow2', SAMPLE_USERS)}
      onConfirm={noop}
    />
  ),
};

/** Deleting an unused image: one sentence and the button. */
export const DeleteUnused: Story = {
  render: () => (
    <DeleteImageDialog
      open
      onClose={noop}
      image={image('pfsense-2.7.qcow2')}
      use={{ users: [], known: true }}
      onConfirm={noop}
    />
  ),
};

/** Deleting an image that something not read may use: the warning, and its name to type. */
export const DeleteNotKnown: Story = {
  render: () => (
    <DeleteImageDialog
      open
      onClose={noop}
      image={image('pfsense-2.7.qcow2')}
      use={{ users: [], known: false }}
      onConfirm={noop}
    />
  ),
};

/** The fix: the command to run on the host. */
export const FixCommand: Story = {
  render: () => <FixDialog open onClose={noop} image={image('opnsense-24.7.vmdk')} folder="~/.heracles/vm" />,
};

/** An archive: Heracles never decompresses it, so only the command. */
export const FixDecompress: Story = {
  render: () => (
    <FixDialog open onClose={noop} image={image('mikrotik-chr-7.15.img.xz')} folder="~/.heracles/vm" />
  ),
};
