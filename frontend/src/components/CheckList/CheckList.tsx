import {
  CheckIcon,
  FailIcon,
  InfoIcon,
  RerunIcon,
  SpinnerIcon,
  WarningIcon,
  type IconComponent,
} from '../../icons';
import { Button } from '../Button';
import { CodeBlock } from '../CodeBlock';
import { Tag } from '../Tag';
import './CheckList.css';

/** The outcome of a check; checking means it is running now. */
export type CheckStatus = 'passed' | 'warning' | 'failed' | 'info' | 'checking';

export interface CheckItem {
  id: string;
  label: string;
  status: CheckStatus;
  /** What was found, in one or two sentences. */
  detail: string;
  /** Who needs the check, as a Tag: "vm nodes". Left out when everything needs it. */
  scope?: string | undefined;
  /** What the outcome blocks: "Blocks every deploy." Shown in the detailed form only. */
  impact?: string | undefined;
  /** Shell commands that fix it, shown in a CodeBlock in the detailed form only. */
  remedy?: string | undefined;
}

export interface CheckListProps {
  items: readonly CheckItem[];
  /**
   * detailed: one card per check with its impact and remedy, for checks that need attention.
   * compact: one row per check, for those that passed.
   */
  density?: 'detailed' | 'compact';
  /** Runs one check again; each item gets a Re-run button, gone while the item is checking. */
  onRerun?: (id: string) => void;
  /** Each item's DOM id is this prefix plus its id, so a link can point at one check. */
  idPrefix?: string;
  /** The level of each check's heading in the detailed form. */
  headingLevel?: 2 | 3 | 4;
}

const LOOK: Record<CheckStatus, { icon: IconComponent; word: string }> = {
  passed: { icon: CheckIcon, word: 'Passed' },
  warning: { icon: WarningIcon, word: 'Warning' },
  failed: { icon: FailIcon, word: 'Failed' },
  info: { icon: InfoIcon, word: 'Info' },
  checking: { icon: SpinnerIcon, word: 'Checking' },
};

/** A check's outcome as an icon and a word, never color alone. */
function Outcome({ status }: { status: CheckStatus }) {
  const { icon: Icon, word } = LOOK[status];
  return (
    <span className={`hs-checklist__status hs-checklist__status--${status}`}>
      <Icon className={status === 'checking' ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />
      {word}
    </span>
  );
}

/**
 * Checks and their outcomes: a status icon and word, the label, what was found, who needs it and,
 * in the detailed form, what it blocks and the commands that fix it. Each check can be run again.
 */
export function CheckList({
  items,
  density = 'detailed',
  onRerun,
  idPrefix,
  headingLevel = 3,
}: CheckListProps) {
  const Heading = `h${String(headingLevel)}` as 'h2' | 'h3' | 'h4';
  const action = (item: CheckItem) => {
    if (!onRerun) return null;
    // While checking, the outcome already says so: the action slot stays empty.
    if (item.status === 'checking') return null;
    return (
      <Button
        label={density === 'compact' ? `Re-run ${item.label}` : 'Re-run'}
        aria-label={`Re-run ${item.label}`}
        variant={density === 'compact' ? 'ghost' : 'secondary'}
        size="sm"
        iconOnly={density === 'compact'}
        icon={RerunIcon}
        onClick={() => {
          onRerun(item.id);
        }}
      />
    );
  };

  return (
    <ul className={`hs-checklist hs-checklist--${density}`}>
      {items.map((item) => {
        const checking = item.status === 'checking';
        const id = idPrefix === undefined ? undefined : `${idPrefix}${item.id}`;
        if (density === 'compact') {
          return (
            <li
              key={item.id}
              id={id}
              className="hs-checklist__item hs-checklist__item--compact"
              aria-busy={checking || undefined}
            >
              <Outcome status={item.status} />
              <span className="hs-checklist__label">{item.label}</span>
              <span className="hs-checklist__detail">
                {item.detail}
                {item.scope && <Tag label={item.scope} tone="muted" />}
              </span>
              <span className="hs-checklist__action">{action(item)}</span>
            </li>
          );
        }
        const { icon: Icon } = LOOK[item.status];
        return (
          <li
            key={item.id}
            id={id}
            className="hs-checklist__item hs-checklist__item--detailed"
            aria-busy={checking || undefined}
          >
            <div className="hs-checklist__main">
              <Icon
                className={`hs-icon hs-checklist__icon hs-checklist__icon--${item.status}${checking ? ' hs-spinner' : ''}`}
                aria-hidden
              />
              <div className="hs-checklist__body">
                <div className="hs-checklist__title">
                  <Heading className="hs-checklist__label">{item.label}</Heading>
                  <Outcome status={item.status} />
                  {item.scope && <Tag label={item.scope} tone="muted" />}
                </div>
                <p className="hs-checklist__detail">{item.detail}</p>
                {item.impact && !checking && <p className="hs-checklist__impact">{item.impact}</p>}
              </div>
              <div className="hs-checklist__action">{action(item)}</div>
            </div>
            {item.remedy && !checking && (
              <div className="hs-checklist__remedy">
                <CodeBlock code={item.remedy} variant="shell" />
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}
