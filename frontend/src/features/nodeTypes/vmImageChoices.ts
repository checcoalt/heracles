import { createContext, useContext } from 'react';

/** A file of the VM images library, as a node's disk, kernel or USB picker offers it. */
export interface VmImageChoice {
  name: string;
  sizeBytes: number;
  /** What the backend says the file can be: a disk, a kernel, a USB image. */
  usableAs: readonly ('disk' | 'kernel' | 'usb')[];
}

/**
 * The VM images library for the node type editor and the node dialog. A route that shows either
 * provides it, from the backend; empty without a provider, so nothing sample shows in the app.
 */
export const VmImageChoices = createContext<readonly VmImageChoice[]>([]);

/** The library's files the pickers offer. */
export function useVmImageChoices(): readonly VmImageChoice[] {
  return useContext(VmImageChoices);
}
