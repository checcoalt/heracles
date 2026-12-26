import { useCallback } from 'react';
import { Button, Dialog, Skeleton } from '../../../components';
import { LoadFailedNotice } from '../../../features/loading/LoadFailed';
import { useResource } from '../../../hooks/useResource';
import { useSlow } from '../../../hooks/useSlow';
import { FileEditorDialog, type FileEditorDialogProps } from './FileEditorDialog';
import type { BufferState } from './types';

export interface FileEditorLoaderProps extends Omit<FileEditorDialogProps, 'content'> {
  /** Reads the file's text (GetScenarioFile). */
  readFile: (path: string) => Promise<string>;
}

/**
 * The file editor once its text is read: the dialog shows a loading state, then the editor, or
 * the reason with Retry.
 */
export function FileEditorLoader({ readFile, ...props }: FileEditorLoaderProps) {
  const { file, onClose } = props;
  const text = useResource(useCallback(() => readFile(file.path), [readFile, file.path]));
  const slow = useSlow(text.status === 'loading');
  if (text.data !== undefined) return <FileEditorDialog {...props} content={text.data} />;

  return (
    <Dialog
      open
      size="lg"
      title={file.path}
      onClose={onClose}
      footer={(requestClose) => <Button label="Close" onClick={requestClose} />}
    >
      {text.status === 'failed' ? (
        <LoadFailedNotice what={file.path} reason={text.failure} onRetry={text.reload} />
      ) : (
        <div className="sc-fe" aria-busy>
          <p className="hs-visually-hidden" role="status">
            Loading {file.path}
          </p>
          {slow && [0.7, 0.5, 0.8, 0.4].map((w, i) => <Skeleton key={i} width={w} />)}
        </div>
      )}
    </Dialog>
  );
}

/** The calls the editor of a scenario's file runs on. */
export interface FileEditorCalls {
  /** Reads the text of a file for the editor (GetScenarioFile); a rejection shows its reason. */
  readFile: (path: string) => Promise<string>;
  /** Writes a file's text (PutScenarioFile). */
  onSave: (path: string, content: string) => Promise<void> | void;
  /** The other version of the open file, when a save met a change made elsewhere. */
  theirs?: { path: string; content: string };
  /** The user chose between the two versions: `theirs` goes. */
  onConflictSettled?: () => void;
  /** The unsaved work of the open file changed; undefined once clean or closed. */
  onBufferChange?: (path: string, state: BufferState | undefined) => void;
}

/** The editor of a scenario's file on the calls of the Files panel, wherever the file is opened from. */
export function ScenarioFileEditor({
  file,
  calls,
  deployed = false,
  onClose,
}: Pick<FileEditorLoaderProps, 'file' | 'deployed' | 'onClose'> & {
  calls: FileEditorCalls;
}) {
  const { theirs, onConflictSettled } = calls;
  return (
    <FileEditorLoader
      file={file}
      readFile={calls.readFile}
      deployed={deployed}
      {...(theirs?.path === file.path && { theirs: theirs.content })}
      onClose={onClose}
      onSave={(content) => calls.onSave(file.path, content)}
      {...(onConflictSettled && { onConflictSettled })}
      onWorkChange={(state) => calls.onBufferChange?.(file.path, state)}
    />
  );
}
