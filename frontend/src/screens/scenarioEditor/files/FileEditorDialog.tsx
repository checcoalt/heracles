import { useEffect, useId, useRef, useState } from 'react';
import {
  Banner,
  Button,
  CodeEditor,
  Dialog,
  formatBytes,
  languageLabel,
  languageOf,
  useToast,
  type CursorPosition,
} from '../../../components';
import type { BufferState, ScenarioFile } from './types';

export interface FileEditorDialogProps {
  file: ScenarioFile;
  /** The file's text as last read; after a change elsewhere, the new text. */
  content: string;
  onClose: () => void;
  /** Writes the text (PutScenarioFile); a rejection keeps the dialog open with the error. */
  onSave: (content: string) => Promise<void> | void;
  /** The scenario is deployed: the footer says when the nodes see the edit. */
  deployed?: boolean;
  /** The file changed elsewhere since it opened: Save never writes over it unasked. */
  changedElsewhere?: boolean;
  /** Reload took the other version; the screen clears `changedElsewhere`. */
  onReload?: () => void;
  /** The unsaved work the text holds changed; undefined once clean or closed (UpdateEditingSession). */
  onWorkChange?: (state: BufferState | undefined) => void;
}

/** "plant-1", "plant-1 and plc-2", "a, b and c". */
function names(list: readonly string[]): string {
  if (list.length <= 1) return list.join('');
  return `${list.slice(0, -1).join(', ')} and ${list[list.length - 1] ?? ''}`;
}

/** What the footer says while deployed: who sees the edit, and when. */
function runningNote(file: ScenarioFile): string {
  const users = (file.users ?? []).map((u) => u.node);
  if (users.length === 0) return 'Running: a node that uses it sees the edit at its next deploy.';
  const one = users.length === 1;
  return `Running: ${names(users)} ${one ? 'reads' : 'read'} it at ${one ? 'its' : 'their'} next deploy.`;
}

/**
 * The editor of one text file, in a large dialog: the path as its title with a dot for unsaved
 * edits, the language, size and users under it, a code editor, and the caret position. Save and
 * Ctrl+S write the file; closing with unsaved edits asks to save or discard.
 */
export function FileEditorDialog({
  file,
  content,
  onClose,
  onSave,
  deployed = false,
  changedElsewhere = false,
  onReload,
  onWorkChange,
}: FileEditorDialogProps) {
  const toast = useToast();
  const statusId = useId();
  const [base, setBase] = useState(content);
  const [draft, setDraft] = useState(content);
  const [at, setAt] = useState<CursorPosition>({ line: 1, column: 1 });
  const [keepMine, setKeepMine] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<string>();
  const dirty = draft !== base;
  const conflict = changedElsewhere && !keepMine;
  const language = languageOf(file.path);
  const users = (file.users ?? []).map((u) => u.node);
  const work: BufferState | undefined = saving ? 'saving' : !dirty ? undefined : failure ? 'error' : 'dirty';

  // Report each change of the unsaved work, and none left when the dialog goes.
  const reportWork = useRef(onWorkChange);
  useEffect(() => {
    reportWork.current = onWorkChange;
  });
  useEffect(() => {
    reportWork.current?.(work);
  }, [work]);
  useEffect(
    () => () => {
      reportWork.current?.(undefined);
    },
    [],
  );

  const save = async (thenClose: boolean) => {
    if (saving || conflict) return;
    setSaving(true);
    setFailure(undefined);
    try {
      await onSave(draft);
      setBase(draft);
      setKeepMine(false);
      toast({ tone: 'success', text: `Saved ${file.path}` });
      if (thenClose) onClose();
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  // Ctrl+S anywhere in the dialog, the editor included; the browser's own Save page stays out.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void save(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
    };
  });

  const meta = [
    languageLabel(language),
    formatBytes(new Blob([draft]).size),
    users.length > 0 ? `used by ${names(users)}` : 'not used by any node',
  ].join(', ');

  return (
    <Dialog
      open
      size="lg"
      title={
        <span className="sc-fe__title">
          {file.path}
          {dirty && <span className="sc-fe__dot" aria-hidden />}
        </span>
      }
      dirty={dirty}
      dirtyName={file.path}
      // While the file changed elsewhere, saving waits for Reload or Keep editing: the guard offers Discard only.
      {...(conflict ? {} : { onSaveAndClose: () => void save(true) })}
      busy={saving}
      busyNote={`Saving ${file.path}`}
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <p className="sc-fe__status" id={statusId}>
            <span>
              Ln {at.line}, Col {at.column}
            </span>
            {deployed && <span>{runningNote(file)}</span>}
          </p>
          <Button label="Close" onClick={requestClose} />
          <Button
            label="Save"
            variant="primary"
            busy={saving}
            {...(conflict ? { disabledReason: 'Reload or keep editing first.' } : {})}
            onClick={() => void save(false)}
          />
        </>
      )}
    >
      <div className="sc-fe">
        <p className="sc-fe__meta">
          {meta}
          {dirty && <span className="sc-fe__unsaved">Unsaved edits</span>}
        </p>
        {conflict && (
          <Banner
            tone="warning"
            live
            title={`${file.path} changed elsewhere since you opened it.`}
            actions={
              <>
                <Button
                  label="Reload"
                  size="sm"
                  onClick={() => {
                    setBase(content);
                    setDraft(content);
                    onReload?.();
                  }}
                />
                <Button
                  label="Keep editing"
                  size="sm"
                  onClick={() => {
                    setKeepMine(true);
                  }}
                />
              </>
            }
          >
            Reload shows that version and drops your edits. Keep editing keeps yours: Save then writes them
            over it.
          </Banner>
        )}
        {failure && (
          <Banner tone="danger" live title={`${file.path} was not saved.`}>
            {failure}
          </Banner>
        )}
        <div className="sc-fe__editor">
          <CodeEditor
            label={file.path}
            value={draft}
            onChange={setDraft}
            language={language}
            onCursorChange={setAt}
            describedBy={statusId}
          />
        </div>
      </div>
    </Dialog>
  );
}
