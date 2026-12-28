import { useId, useRef, useState } from 'react';
import { Button, CodeBlock, CodeEditor, Dialog, FieldError } from '../../components';
import { EditIcon, ViewIcon, UploadIcon } from '../../icons';
import { count } from '../../format/plural';

export interface DockerfileFieldProps {
  value: string;
  onChange: (dockerfile: string) => void;
  /** The editor closed: the form checks the field then. */
  onBlur: () => void;
  error?: string | undefined;
  /** The Dockerfile can be read, not changed. */
  readOnly?: boolean;
}

/** The image a Dockerfile starts from and its length: "FROM alpine:3.20, 12 lines". */
function summary(dockerfile: string): string {
  const lines = dockerfile.trim().split('\n');
  const from = lines.find((l) => /^\s*FROM\s/i.test(l)) ?? lines[0] ?? '';
  return `${from.trim()}, ${count(lines.length, 'line')}`;
}

/**
 * A Dockerfile in a form: the image it starts from, a button that opens it in the code editor,
 * and one that loads it from a file. What is typed is the form's at once, and saved with it.
 */
export function DockerfileField({ value, onChange, onBlur, error, readOnly = false }: DockerfileFieldProps) {
  const id = useId();
  const file = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const written = value.trim() !== '';
  const close = () => {
    setOpen(false);
    onBlur();
  };
  return (
    <div className="sc-mn-dockerfile" role="group" aria-labelledby={id}>
      <span className="hs-field__label" id={id}>
        Dockerfile
      </span>
      {written && <code className="sc-mn-dockerfile__summary">{summary(value)}</code>}
      {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
      <div className="sc-mn-dockerfile__actions" data-invalid={error ? true : undefined}>
        <Button
          label={readOnly ? 'View Dockerfile' : written ? 'Edit Dockerfile' : 'Write Dockerfile'}
          icon={readOnly ? ViewIcon : EditIcon}
          size="sm"
          aria-describedby={error ? `${id}-error` : undefined}
          onClick={() => {
            setOpen(true);
          }}
        />
        {!readOnly && (
          <Button
            label="Load from file"
            icon={UploadIcon}
            variant="ghost"
            size="sm"
            onClick={() => file.current?.click()}
          />
        )}
        <input
          ref={file}
          type="file"
          hidden
          onChange={(e) => {
            void e.target.files?.[0]?.text().then(onChange);
            // So that the same file, edited, can be chosen again.
            e.target.value = '';
          }}
        />
      </div>
      {open && (
        <Dialog open size="lg" title="Dockerfile" onClose={close}>
          {readOnly ? (
            <CodeBlock language="dockerfile" code={value} />
          ) : (
            <CodeEditor label="Dockerfile" language="dockerfile" value={value} onChange={onChange} />
          )}
        </Dialog>
      )}
    </div>
  );
}
