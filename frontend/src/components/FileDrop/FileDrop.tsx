import { useId, useState, type DragEvent } from 'react';
import { ArchiveIcon, CloseIcon, UploadIcon } from '../../icons';
import { Button } from '../Button';
import { FieldError } from '../Field';
import { Progress } from '../Progress';
import { formatBytes } from '../../format/bytes';
import './FileDrop.css';

export interface FileDropProps {
  label: string;
  /** File name endings it takes, such as [".tar.gz", ".tgz"]; checked on drop and on choice. */
  accept: readonly string[];
  /** The largest file it takes, in bytes. */
  maxBytes?: number;
  /** The chosen file, or null. */
  file: File | null;
  onFile: (file: File | null) => void;
  hint?: string;
  /** An error from outside, such as "Choose an archive" on submit; wins over its own checks. */
  error?: string | undefined;
  /** Upload progress from 0 to 1 while the file is sent; the file cannot be changed meanwhile. */
  progress?: number;
  /** Stops the upload; offered until every byte is sent. */
  onCancel?: () => void;
}

/** Why `file` is refused, or undefined when it is fine. */
export function checkFile(file: File, accept: readonly string[], maxBytes?: number): string | undefined {
  const name = file.name.toLowerCase();
  if (!accept.some((a) => name.endsWith(a.toLowerCase())))
    return `${file.name} is not an archive this takes. Choose a ${accept.join(' or ')} file.`;
  if (maxBytes !== undefined && file.size > maxBytes)
    return `${file.name} is ${formatBytes(file.size)}; the limit is ${formatBytes(maxBytes)}.`;
  return undefined;
}

/**
 * One file, dropped on the zone or chosen with its button. It checks the name ending and the size
 * at once and says what is wrong; once a file is chosen it shows its name and size with Remove,
 * and while uploading a progress bar that locks the choice.
 */
export function FileDrop({
  label,
  accept,
  maxBytes,
  file,
  onFile,
  hint,
  error,
  progress,
  onCancel,
}: FileDropProps) {
  const inputId = useId();
  const messageId = useId();
  const [over, setOver] = useState(false);
  const [problem, setProblem] = useState<string>();
  const uploading = progress !== undefined;
  const message = error ?? problem;

  const take = (f: File | undefined) => {
    if (!f) return;
    const why = checkFile(f, accept, maxBytes);
    setProblem(why);
    onFile(why ? null : f);
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setOver(false);
    if (!uploading) take(e.dataTransfer.files[0]);
  };

  return (
    <div className="hs-field">
      <span className="hs-field__label" id={`${inputId}-label`}>
        {label}
      </span>
      {file ? (
        <div className="hs-filedrop hs-filedrop--chosen">
          <ArchiveIcon className="hs-icon" aria-hidden />
          <div className="hs-filedrop__file">
            <span className="hs-filedrop__name">{file.name}</span>
            <span className="hs-filedrop__size">{formatBytes(file.size)}</span>
          </div>
          {uploading ? (
            <div className="hs-filedrop__progress">
              <Progress
                label={`Uploading ${file.name}`}
                value={progress}
                {...(onCancel &&
                  progress < 1 && {
                    action: <Button label="Cancel upload" variant="ghost" size="sm" onClick={onCancel} />,
                  })}
              />
            </div>
          ) : (
            <Button
              label={`Remove ${file.name}`}
              variant="ghost"
              size="sm"
              iconOnly
              icon={CloseIcon}
              onClick={() => {
                setProblem(undefined);
                onFile(null);
              }}
            />
          )}
        </div>
      ) : (
        <div
          className={['hs-filedrop', over && 'is-over', message && 'is-invalid'].filter(Boolean).join(' ')}
          onDragOver={(e) => {
            e.preventDefault();
            setOver(true);
          }}
          onDragLeave={() => {
            setOver(false);
          }}
          onDrop={onDrop}
        >
          <UploadIcon className="hs-icon hs-filedrop__icon" aria-hidden />
          <p className="hs-filedrop__text">
            Drop the file here, or{' '}
            <label htmlFor={inputId} className="hs-filedrop__choose">
              choose a file
            </label>
          </p>
          <input
            id={inputId}
            type="file"
            className="hs-visually-hidden"
            accept={accept.join(',')}
            aria-labelledby={`${inputId}-label`}
            aria-describedby={messageId}
            aria-invalid={message ? true : undefined}
            onChange={(e) => {
              take(e.target.files?.[0]);
              e.target.value = '';
            }}
          />
        </div>
      )}
      {message ? (
        <FieldError id={messageId}>{message}</FieldError>
      ) : (
        <p className="hs-field__hint" id={messageId}>
          {hint ??
            `${accept.join(' or ')}${maxBytes === undefined ? '' : `, up to ${formatBytes(maxBytes)}`}`}
        </p>
      )}
    </div>
  );
}
