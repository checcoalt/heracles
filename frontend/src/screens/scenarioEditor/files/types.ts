/** The Git state of a file since the last commit. */
export type GitMark = 'modified' | 'added' | 'deleted';

/** A node that uses a file, and how: "plant-1 runs it as its plant script". */
export interface FileUser {
  node: string;
  verb: 'runs' | 'reads' | 'loads';
  /** What the file is to the node: "plant script", "PLC program". */
  as: string;
}

/** A file under src/files, as ListScenarioFiles reports it with what uses it. */
export interface ScenarioFile {
  /** Relative to src/files, with forward slashes: "plc/plant.py". */
  path: string;
  size: number;
  /** Not text: Enter downloads it instead of opening the editor. */
  binary?: boolean;
  users?: readonly FileUser[];
  git?: GitMark;
}

/** A folder or a file of the tree, with its children for a folder. */
export type TreeNode =
  | { kind: 'folder'; path: string; name: string; children: TreeNode[] }
  | { kind: 'file'; path: string; name: string; file: ScenarioFile };

/** Where an open editor's text stands when it holds unsaved work; a clean editor has none. */
export type BufferState = 'dirty' | 'saving' | 'error';
