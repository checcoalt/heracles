import { createContext, useContext } from 'react';
import { useResource } from '../../hooks/useResource';

/** A file of the VM images library, as a node's disk, kernel or USB picker offers it. */
export interface VmImageChoice {
  name: string;
  sizeBytes: number;
  /** What the backend says the file can be: a disk, a kernel, a USB image. */
  usableAs: readonly ('disk' | 'kernel' | 'usb')[];
}

/** Reads nothing: what the pickers offer without a provider, so nothing sample shows in the app. */
const none = () => Promise.resolve<readonly VmImageChoice[]>([]);

/**
 * How the VM images library is read, for the node type editor and the node dialog. A route that
 * shows either provides it, from the backend.
 */
export const VmImageChoices = createContext<() => Promise<readonly VmImageChoice[]>>(none);

/** The library's files the pickers offer, read when the pickers show. */
export function useVmImageChoices(): readonly VmImageChoice[] {
  return useResource(useContext(VmImageChoices)).data ?? [];
}
