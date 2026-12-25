import { Link } from 'react-router-dom';
import { Banner, Button, Dialog } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { KIND_TEXT } from '../inventory';
import type { RemoveTarget } from './RemoveResourceDialog';
import '../DockerPage.css';

export interface BulkRemoveDialogProps {
  open: boolean;
  onClose: () => void;
  /** The selected rows of one kind, removable or not. */
  targets: readonly RemoveTarget[];
  /** Confirmed: receives only the targets that can be removed. */
  onConfirm: (removable: readonly RemoveTarget[]) => void;
}

/** "3 images" or "1 image". */
function count(n: number, t: RemoveTarget): string {
  return `${String(n)} ${n === 1 ? KIND_TEXT[t.kind].one : KIND_TEXT[t.kind].noun}`;
}

/** The verb after a count: "1 image goes", "3 images go". */
function verb(n: number, one: string, many: string): string {
  return n === 1 ? one : many;
}

/**
 * Remove a selection at once. Rows that cannot be removed stay selected-but-kept: the dialog names
 * them with the reason and removes the rest, so a mixed selection never fails as a whole.
 */
export function BulkRemoveDialog({ open, onClose, targets, onConfirm }: BulkRemoveDialogProps) {
  const first = targets[0];
  if (!first) return null;
  const removable = targets.filter((t) => !t.blocked);
  const kept = targets.filter((t) => t.blocked);
  const live = removable.filter((t) => t.live);
  const running = [
    ...new Map(live.flatMap((t) => (t.scenario ? [[t.scenario.id, t.scenario]] : []))).values(),
  ];
  const others = removable.filter((t) => t.isHeracles === false).length;
  const bytes = removable.reduce((s, t) => s + Math.max(0, t.sizeBytes ?? 0), 0);
  const kind = first.kind;

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={
        removable.length > 0
          ? `Remove ${count(removable.length, first)}?`
          : `None of these ${KIND_TEXT[kind].noun} can be removed`
      }
      size="sm"
      footer={(close) =>
        removable.length > 0 ? (
          <>
            <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
            <Button
              label={`Remove ${count(removable.length, first)}`}
              variant="danger"
              onClick={() => {
                onConfirm(removable);
              }}
            />
          </>
        ) : (
          <Button label="Close" variant="primary" data-autofocus onClick={close} />
        )
      }
    >
      {running.map((sc) => (
        <Banner key={sc.id} tone="warning" title={`${sc.name} is running.`}>
          {`The scenario goes on without ${count(live.filter((t) => t.scenario?.id === sc.id).length, first)}, which cannot be started again. `}
          <Link to={`/scenarios/${sc.id}`}>Open {sc.name}</Link> to stop it cleanly instead.
        </Banner>
      ))}
      {removable.length > 0 && (
        <p className="sc-docker-text">
          {kind === 'networks'
            ? `${count(removable.length, first)} ${verb(removable.length, 'goes', 'go')}. This cannot be undone.`
            : `${count(removable.length, first)} ${verb(removable.length, 'goes', 'go')}, freeing ${formatBytes(bytes)}. ${kind === 'volumes' ? 'Their data is lost for good.' : 'This cannot be undone.'}`}
          {others > 0 &&
            (removable.length === 1
              ? ' Heracles did not create it: anything outside Heracles that uses it loses it.'
              : ` ${String(others)} of them Heracles did not create: anything outside Heracles that uses them loses them.`)}
        </p>
      )}
      {kept.length > 0 && (
        <>
          <p className="sc-docker-text">{`${count(kept.length, first)} ${verb(kept.length, 'stays', 'stay')}:`}</p>
          <ul className="sc-docker-kept">
            {kept.map((t) => (
              <li key={t.id}>
                <code className="sc-docker-code">{t.label}</code>
                <span className="sc-docker-sub">{t.blocked}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </Dialog>
  );
}
