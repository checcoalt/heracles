import { useCallback, type ReactNode } from 'react';
import { Button, Skeleton } from '../../components';
import { WarningIcon } from '../../icons';
import { REQUIREMENT_LABELS } from './catalog';
import type { TutorialTemplate } from './types';
import { useResource } from '../../hooks/useResource';
import './TryItCard.css';
import { LoadFailedNotice } from '../../features/loading/LoadFailed';

export interface TryItCardProps {
  templateId: string;
  loadTemplate: (id: string) => Promise<TutorialTemplate>;
  /** The reader chose Try it yourself on the loaded template. */
  onTry: (template: TutorialTemplate) => void;
  /** The side panel's short form: name, size and the button. */
  compact?: boolean;
}

/**
 * A chapter's scenario: what trying it creates (name, size, what the host needs beyond the core
 * profile) and the button that opens the Try it dialog.
 */
export function TryItCard({ templateId, loadTemplate, onTry, compact = false }: TryItCardProps) {
  const load = useCallback(() => loadTemplate(templateId), [loadTemplate, templateId]);
  const answer = useResource(load);
  const template = answer.data;
  const failure = answer.status === 'failed' ? answer.failure : undefined;

  if (failure) {
    return <LoadFailedNotice what="this chapter's scenario" reason={failure} onRetry={answer.reload} />;
  }
  return (
    // The short form sits in the labelled side panel: one region per page named "Try it yourself".
    <Frame compact={compact}>
      {!template ? (
        <div
          className="sc-tut-tryit__loading"
          role="status"
          aria-busy="true"
          aria-label="Loading the scenario"
        >
          <Skeleton width={0.6} />
          <Skeleton width={0.9} />
        </div>
      ) : (
        <>
          <div className="sc-tut-tryit__text">
            <span className="sc-tut-tryit__name">{template.name}</span>
            {!compact && <span className="sc-tut-tryit__description">{template.description}</span>}
            <span className="sc-tut-tryit__meta">
              {template.nodes} {template.nodes === 1 ? 'node' : 'nodes'}
            </span>
          </div>
          {!compact &&
            (template.requirements.length === 0 ? (
              <p className="sc-tut-tryit__meta">Runs on any host with the core profile.</p>
            ) : (
              <div className="sc-tut-tryit__needs">
                <span className="sc-tut-tryit__needs-title">
                  <WarningIcon className="hs-icon" aria-hidden /> Needs more than the core profile:
                </span>
                <ul>
                  {template.requirements.map((r) => (
                    <li key={r}>{REQUIREMENT_LABELS[r]}</li>
                  ))}
                </ul>
              </div>
            ))}
          <Button
            label="Try it yourself"
            variant={compact ? 'secondary' : 'primary'}
            onClick={() => {
              onTry(template);
            }}
          />
        </>
      )}
    </Frame>
  );
}

/** The card's box: a named region in the chapter, a plain box in the side panel. */
function Frame({ compact, children }: { compact: boolean; children: ReactNode }) {
  return compact ? (
    <div className="sc-tut-tryit is-compact">{children}</div>
  ) : (
    <section className="sc-tut-tryit" aria-label="Try it yourself">
      {children}
    </section>
  );
}
