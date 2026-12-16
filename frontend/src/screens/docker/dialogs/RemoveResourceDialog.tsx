import { Link } from 'react-router-dom';
import { Banner, Button, Dialog } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { KIND_TEXT } from '../inventory';
import type { DockerKind, ScenarioRef } from '../types';
import '../DockerPage.css';

/** A single resource to remove, as the page describes it. */
export interface RemoveTarget {
  kind: Exclude<DockerKind, 'buildCache'>;
  id: string;
  label: string;
  isHeracles: boolean;
  sizeBytes?: number;
  /** The scenario it belongs to, and the node for a container. */
  scenario?: ScenarioRef;
  node?: string;
  /** A live container of a running scenario: removing it degrades the run. */
  live?: boolean;
  /** Why it cannot be removed now (in use, Docker's own); unset when it can. */
  blocked?: string;
}

export interface RemoveResourceDialogProps {
  open: boolean;
  onClose: () => void;
  target: RemoveTarget;
  /** Confirmed: the dialog closes and the row shows the removal running. */
  onConfirm: () => void;
}

/** What a removal of `t` loses, in one sentence. */
function loss(t: RemoveTarget): string {
  switch (t.kind) {
    case 'containers':
      return `What the container wrote (${formatBytes(t.sizeBytes ?? 0)}) is lost. Its image stays.`;
    case 'images':
      return t.isHeracles
        ? 'The next deploy that needs it builds it again.'
        : 'Anything that needs it must pull it again.';
    case 'volumes':
      return 'Its data is lost for good.';
    case 'networks':
      return 'No container is attached to it; a scenario that uses it creates it again on its next deploy.';
  }
}

/** Remove one container, image, volume or network, with what it costs and who else may lose it. */
export function RemoveResourceDialog({ open, onClose, target: t, onConfirm }: RemoveResourceDialogProps) {
  const one = KIND_TEXT[t.kind].one;
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={`Remove ${t.label}?`}
      size="sm"
      footer={(close) => (
        <>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          <Button label={`Remove ${one}`} variant="danger" onClick={onConfirm} />
        </>
      )}
    >
      {t.live && t.scenario && (
        <>
          <Banner tone="warning" title={`${t.scenario.name} is running.`}>
            {t.node ? (
              <>
                This is its node <code className="sc-docker-code">{t.node}</code>: removing it stops the node,
                and the scenario turns Degraded.
              </>
            ) : (
              'Removing it stops part of the run, and the scenario turns Degraded.'
            )}
          </Banner>
          <p className="sc-docker-text">
            To end the run cleanly, stop the scenario instead:{' '}
            <Link to={`/scenarios/${t.scenario.id}`}>open {t.scenario.name}</Link>.
          </p>
        </>
      )}
      {!t.isHeracles && (
        <p className="sc-docker-text">
          Heracles did not create this {one}: anything outside Heracles that uses it loses it.
        </p>
      )}
      <p className="sc-docker-text">{loss(t)} This cannot be undone.</p>
    </Dialog>
  );
}
