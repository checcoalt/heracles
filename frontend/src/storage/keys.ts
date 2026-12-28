/**
 * Every key the app keeps in the browser's localStorage, in one place so two features never pick
 * the same one. A key whose value changes shape gets a new version suffix, so old data is ignored.
 */
export const STORAGE_KEYS = {
  theme: 'heracles.theme',
  keepNotifications: 'heracles.keepNotifications',
  singleKeyShortcuts: 'heracles.singleKeyShortcuts',
  sidebarCollapsed: 'heracles.sidebar.collapsed',
  /** Prefix of the saved panel sizes, one key per panel. */
  panelSize: 'heracles.panel.',
  libraryClosedGroups: 'heracles.editor.libraryClosedGroups',
  editorView: 'heracles.editor.view',
  logText: 'heracles.log.text',
  recordRun: 'heracles.editor.recordRun',
  tutorialProgress: 'heracles.tutorials.progress.v1',
} as const;
