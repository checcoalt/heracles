import { useEffect, useRef, useState } from 'react';
import { Button, Dialog, Skeleton } from '../../../components';
import { LoadFailedNotice } from '../../../features/loading/LoadFailed';
import { errorMessage } from '../../../format/errorMessage';
import { useSlow } from '../../../hooks/useSlow';
import { FileEditorDialog, type FileEditorDialogProps } from './FileEditorDialog';

export interface FileEditorLoaderProps extends Omit<FileEditorDialogProps, 'content'> {
  /** Reads the file's text (GetScenarioFile). */
  readFile: (path: string) => Promise<string>;
}

/** Where the text of the open file stands. */
type Text =
  | { state: 'loading' }
  | { state: 'failed'; reason: string }
  | { state: 'ready'; content: string; changedElsewhere: boolean };

/**
 * The file editor once its text is read: the dialog shows a loading state, then the editor, or
 * the reason with Retry. When the file changed elsewhere, the editor is told only once the other
 * version is read, so Reload always has it.
 */
export function FileEditorLoader({ readFile, changedElsewhere = false, ...props }: FileEditorLoaderProps) {
  const { file, onClose } = props;
  const [text, setText] = useState<Text>({ state: 'loading' });
  const [attempt, setAttempt] = useState(0);
  const slow = useSlow(text.state === 'loading');
  // The latest reader, so a caller that passes a new function each render does not read again.
  const read = useRef(readFile);
  useEffect(() => {
    read.current = readFile;
  });

  // Read on opening, on Retry, and again when the file changed elsewhere.
  useEffect(() => {
    let live = true;
    read.current(file.path).then(
      (content) => {
        if (live) setText({ state: 'ready', content, changedElsewhere });
      },
      (e: unknown) => {
        // A failed read of the other version keeps the editor and its text; the save said why.
        if (!live) return;
        setText((t) =>
          t.state === 'ready'
            ? { ...t, changedElsewhere: false }
            : { state: 'failed', reason: errorMessage(e) },
        );
      },
    );
    return () => {
      live = false;
    };
  }, [file.path, attempt, changedElsewhere]);

  if (text.state === 'ready')
    return (
      <FileEditorDialog
        {...props}
        content={text.content}
        changedElsewhere={changedElsewhere && text.changedElsewhere}
      />
    );

  return (
    <Dialog
      open
      size="lg"
      title={file.path}
      onClose={onClose}
      footer={(requestClose) => <Button label="Close" onClick={requestClose} />}
    >
      {text.state === 'failed' ? (
        <LoadFailedNotice
          what={file.path}
          reason={text.reason}
          onRetry={() => {
            setText({ state: 'loading' });
            setAttempt((n) => n + 1);
          }}
        />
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
