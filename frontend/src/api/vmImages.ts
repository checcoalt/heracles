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
import { call } from './errors';
import { uploadFile } from './upload';
import { PHASES } from './run';
import {
  VMImageFix,
  VMImageFormat,
  VMImageRole,
  VMImageUserKind,
  type ListVMImagesResponse,
  type VMImage as WireImage,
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
 * One image of the library as the page reads it. A format or a role this client does not know is
 * shown as unknown and left out, so a newer backend never makes an image look usable by mistake.
 * `running` names the scenarios running now, to mark the users a deletion would hit hardest.
 */
/** What the backend says a file is, from a listed image or from an inspection. */
export function verdictFromWire(i: WireImage): Verdict {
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

export function imageFromWire(i: WireImage, running: ReadonlySet<string>): VMImage {
  return {
    ...verdictFromWire(i),
    name: i.name,
    sizeBytes: Number(i.sizeBytes),
    ...(i.unreadable && { unreadable: true }),
    modifiedAt: (i.modifiedAt ? timestampDate(i.modifiedAt) : new Date(0)).toISOString(),
    usedBy: i.usedBy.flatMap((u): ImageUser[] => {
      if (u.kind === VMImageUserKind.VM_IMAGE_USER_KIND_NODE_TYPE)
        return [{ kind: 'nodeType', id: u.id, name: u.name || u.id }];
      if (u.kind === VMImageUserKind.VM_IMAGE_USER_KIND_SCENARIO)
        return [
          { kind: 'scenario', id: u.id, name: u.name || u.id, ...(running.has(u.id) && { running: true }) },
        ];
      return [];
    }),
  };
}

/** The library and the disk it lives on, as the page reads them. */
export function libraryFromWire(r: ListVMImagesResponse, running: ReadonlySet<string>): VMLibrary {
  return {
    images: r.images.map((i) => imageFromWire(i, running)),
    diskFreeBytes: Number(r.freeBytes),
    diskTotalBytes: Number(r.totalBytes),
    folder: r.folder,
    maxUploadBytes: Number(r.maxUploadBytes),
    kvm: r.kvmUsable,
  };
}

/** The ids of the scenarios whose nodes are alive now; none when the list does not answer. */
async function runningScenarios(): Promise<ReadonlySet<string>> {
  try {
    const { summaries } = await controlClient.list({});
    return new Set(summaries.filter((s) => isDeployed(PHASES[s.phase])).map((s) => s.id));
  } catch {
    // The library still lists without it: only the "running now" mark is lost.
    return new Set();
  }
}

/** Uploads a file to the library under `name`; the signal cancels it. */
function upload(
  file: File,
  name: string,
  progress: (share: number) => void,
  signal: AbortSignal,
): Promise<unknown> {
  return uploadFile({ case: 'vmImage', value: { name } }, file, progress, signal);
}

/** The calls of the VM images page, as its props name them. */
export const vmImagesApi = {
  /** Lists the library, with the scenarios running now marked among each image's users. */
  load: (): Promise<VMLibrary> =>
    call(async () => {
      const [library, running] = await Promise.all([managementClient.listVMImages({}), runningScenarios()]);
      return libraryFromWire(library, running);
    }),
  /** The files alone, for the pickers of a virtual machine. */
  choices: (): Promise<readonly VMImage[]> =>
    call(async () => libraryFromWire(await managementClient.listVMImages({}), new Set()).images),
  /**
   * Asks the backend what a file is before it is uploaded, from its first bytes, and whether the
   * library can take it as `name`: the rules of the listing and of the upload, so the preview never
   * disagrees with them.
   */
  inspect: (file: File, name: string): Promise<Verdict> =>
    call(async () => {
      const header = new Uint8Array(await file.slice(0, HEADER_BYTES).arrayBuffer());
      const { image, nameProblem } = await managementClient.inspectVMImage({ name, header });
      if (!image) throw new Error('The backend sent no verdict for this file.');
      return { ...verdictFromWire(image), ...(nameProblem && { nameProblem }) };
    }),
  upload,
  /** Deletes one image. */
  remove: (name: string): Promise<void> =>
    call(async () => {
      await managementClient.deleteVMImage({ name });
    }),
};
