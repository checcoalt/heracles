import { Button, CodeBlock, Dialog, Skeleton, type CodeLanguage } from '../../components';
import { useResource } from '../../hooks/useResource';
import { LoadFailedNotice } from '../loading/LoadFailed';

/** A text with its caption, such as the path of its file; the language's name by default. */
export interface Code {
  text: string;
  caption?: string;
}

export interface LoadedCodeProps {
  /** What is read, as a failure names it: "the file". */
  what: string;
  language: CodeLanguage;
  /** Reads the text; a new function reads it again. */
  load: () => Promise<Code>;
}

/** A text read from the backend, read-only. */
export function LoadedCode({ what, language, load }: LoadedCodeProps) {
  const code = useResource(load);
  if (code.status === 'failed')
    return <LoadFailedNotice what={what} reason={code.failure} onRetry={code.reload} />;
  if (code.data === undefined) return <Skeleton />;
  return <CodeBlock language={language} code={code.data.text} caption={code.data.caption} />;
}

/** A text read from the backend, read-only, in a drawer. */
export function CodeDrawer({
  title,
  meta,
  onClose,
  ...code
}: LoadedCodeProps & { title: string; meta: string; onClose: () => void }) {
  return (
    <Dialog
      open
      onClose={onClose}
      title={title}
      variant="drawer"
      meta={meta}
      footer={(close) => <Button label="Close" onClick={close} />}
    >
      <LoadedCode {...code} />
    </Dialog>
  );
}
