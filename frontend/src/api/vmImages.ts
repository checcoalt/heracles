import type { CheckResult } from '../features/diagnostics/types';
import { create } from '@bufbuild/protobuf';
import { isDeployed } from '../features/scenarios/phase';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { HEADER_BYTES } from '../screens/vmImages/types';
import type {
  Fix,
  ImageFormat,
  ImageUser,
  Role,
  VMImage,
  VMLibrary,
  Verdict,
} from '../screens/vmImages/types';
import { controlClient, managementClient } from './client';
import { diagnosticsApi } from './diagnostics';
import { call } from './errors';
import { PHASES } from './run';
import { beginUpload, type Send } from './upload';
import {
  VMImageFix,
  VMImageFormat,
  VMImageRole,
  VMImageUserKind,
  VMImageVerdictSchema,
  type ListVMImagesResponse,
  type VMImage as WireImage,
  type VMImageUser,
  type VMImageVerdict,
} from './generated/heracles/v1/management_pb';

const FORMAT: Partial<Record<VMImageFormat, ImageFormat>> = {
  [VMImageFormat.VM_IMAGE_FORMAT_QCOW2]: 'qcow2',
  [VMImageFormat.VM_IMAGE_FORMAT_ELF]: 'elf',
  [VMImageFormat.VM_IMAGE_FORMAT_ISO]: 'iso',
  [VMImageFormat.VM_IMAGE_FORMAT_RAW]: 'raw',
  [VMImageFormat.VM_IMAGE_FORMAT_VMDK]: 'vmdk',
  [VMImageFormat.VM_IMAGE_FORMAT_VDI]: 'vdi',
  [VMImageFormat.VM_IMAGE_FORMAT_VHDX]: 'vhdx',
  [VMImageFormat.VM_IMAGE_FORMAT_GZIP]: 'gzip',
  [VMImageFormat.VM_IMAGE_FORMAT_XZ]: 'xz',
  [VMImageFormat.VM_IMAGE_FORMAT_ZSTD]: 'zstd',
  [VMImageFormat.VM_IMAGE_FORMAT_LINUX_KERNEL]: 'linux',
};

const ROLE: Partial<Record<VMImageRole, Role>> = {
  [VMImageRole.VM_IMAGE_ROLE_DISK]: 'disk',
  [VMImageRole.VM_IMAGE_ROLE_KERNEL]: 'kernel',
  [VMImageRole.VM_IMAGE_ROLE_USB]: 'usb',
};

const FIX: Partial<Record<VMImageFix, Fix>> = {
  [VMImageFix.VM_IMAGE_FIX_CONVERT]: 'convert',
  [VMImageFix.VM_IMAGE_FIX_FLATTEN]: 'flatten',
  [VMImageFix.VM_IMAGE_FIX_DECOMPRESS]: 'decompress',
};

/**
 * What the backend says a file is, from a listed image or from an inspection. A format or a role this
 * client does not know is shown as unknown and left out, so it never makes an image look usable.
 */
function verdictFromWire(i: VMImageVerdict = create(VMImageVerdictSchema)): Verdict {
  const fix = FIX[i.fix];
  return {
    format: FORMAT[i.format] ?? 'unknown',
    formatText: i.formatText || 'Unknown',
    ...(i.virtualSizeBytes > 0n && { virtualBytes: Number(i.virtualSizeBytes) }),
    usableAs: i.usableAs.flatMap((r) => ROLE[r] ?? []),
    ...(i.problem && { problem: i.problem }),
    ...(fix && { fix }),
  };
}

/** One image of the library as the page reads it. */
export function imageFromWire(i: WireImage): VMImage {
  return {
    ...verdictFromWire(i.verdict),
    name: i.name,
    sizeBytes: Number(i.sizeBytes),
    ...(i.unreadable && { unreadable: true }),
    modifiedAt: (i.modifiedAt ? timestampDate(i.modifiedAt) : new Date(0)).toISOString(),
  };
}

/** One user of the images as the page reads it; `running` holds the scenarios running now. */
function userFromWire(u: VMImageUser, running: ReadonlySet<string>): ImageUser {
  const kind = u.kind === VMImageUserKind.VM_IMAGE_USER_KIND_NODE_TYPE ? 'nodeType' : 'scenario';
  return {
    kind,
    id: u.id,
    name: u.name || u.id,
    images: u.images,
    ...(kind === 'scenario' && running.has(u.id) && { running: true }),
    ...(u.loadError && { loadError: u.loadError }),
  };
}

/** The library and the disk it lives on, as the page reads them. */
export function libraryFromWire(r: ListVMImagesResponse): VMLibrary {
  return {
    images: r.images.map(imageFromWire),
    diskFreeBytes: Number(r.freeBytes),
    diskTotalBytes: Number(r.totalBytes),
    folder: r.folder,
    maxUploadBytes: Number(r.maxUploadBytes),
  };
}

/** The ids of the scenarios whose nodes are alive now; none when the list does not answer. */
async function runningScenarios(): Promise<ReadonlySet<string>> {
  try {
    const { summaries } = await controlClient.list({});
    return new Set(summaries.filter((s) => isDeployed(PHASES[s.phase])).map((s) => s.id));
  } catch {
    // The users still show without it: only the "running now" mark is lost.
    return new Set();
  }
}

/** The calls of the VM images page, as its props name them. */
export const vmImagesApi = {
  /** Lists the library. */
  load: (): Promise<VMLibrary> => call(async () => libraryFromWire(await managementClient.listVMImages({}))),
  /** Lists who uses the images, with the scenarios running now marked. */
  loadUsers: (): Promise<readonly ImageUser[]> =>
    call(async () => {
      const [{ users }, running] = await Promise.all([
        managementClient.listVMImageUsers({}),
        runningScenarios(),
      ]);
      return users.map((u) => userFromWire(u, running));
    }),
  /** Runs the host's checks for the one on KVM. */
  checkKvm: async (): Promise<CheckResult> => {
    const kvm = (await diagnosticsApi.runAll()).find((c) => c.id === 'kvm');
    if (!kvm) throw new Error('The backend has no check on KVM.');
    return kvm;
  },
  /** The files alone, for the pickers of a virtual machine. */
  choices: async (): Promise<readonly VMImage[]> => (await vmImagesApi.load()).images,
  /** Asks the backend what a file is before it is uploaded, from its first bytes: the listing's rules. */
  inspect: (file: File): Promise<Verdict> =>
    call(async () => {
      const header = new Uint8Array(await file.slice(0, HEADER_BYTES).arrayBuffer());
      return verdictFromWire((await managementClient.inspectVMImage({ header })).verdict);
    }),
  /** Asks the backend to take a file under `name`; resolves to what sends its bytes. */
  upload: (file: File, name: string): Promise<Send> =>
    beginUpload({ case: 'vmImage', value: { name } }, file),
  /** Deletes one image. */
  remove: (name: string): Promise<void> =>
    call(async () => {
      await managementClient.deleteVMImage({ name });
    }),
};
