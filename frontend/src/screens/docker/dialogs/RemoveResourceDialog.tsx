import { Link } from 'react-router-dom';
import { Banner, Button, Dialog, InlineCode } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { KIND_TEXT } from '../inventory';
import type { DockerKind, ScenarioRef } from '../types';
import '../DockerPage.css';

/** A single resource to remove, as the page describes it. */
export interface RemoveTarget {
  kind: Exclude<DockerKind, 'buildCache'>;
  id: string;
  label: string;
  /** Whether a Heracles made it; unset for a volume, which records no maker. */
  isHeracles?: boolean;
  sizeBytes?: number;
  /** The scenario it belongs to, and the node for a container. */
  scenario?: ScenarioRef;
  node?: string;
  /** A node of a running scenario, which goes on without it. */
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
      return 'No live container is attached to it; a scenario that uses it creates it again on its next deploy.';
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
                This is its node <InlineCode>{t.node}</InlineCode>: the scenario goes on without it, and the
                node cannot be started again.
              </>
            ) : (
              'The scenario goes on without it, and it cannot be started again.'
            )}
          </Banner>
          <p className="sc-docker-text">
            To end the run cleanly, stop the scenario instead:{' '}
            <Link to={`/scenarios/${t.scenario.id}`}>open {t.scenario.name}</Link>.
          </p>
        </>
      )}
      {t.isHeracles === false && (
        <p className="sc-docker-text">
          Heracles did not create this {one}: anything outside Heracles that uses it loses it.
        </p>
      )}
      <p className="sc-docker-text">{loss(t)} This cannot be undone.</p>
    </Dialog>
  );
}
