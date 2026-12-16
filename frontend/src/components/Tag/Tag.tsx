import type { IconComponent } from '../../icons';
import './Tag.css';

export type TagTone = 'neutral' | 'muted' | 'accent' | 'warning' | 'danger' | 'success';

export interface TagProps {
  /** The word itself; it always says what the tone means, so color is never the only cue. */
  label: string;
  /**
   * neutral reads as plain text, muted as secondary; accent marks the current or chosen one (This
   * branch); the others color the word and the icon.
   */
  tone?: TagTone;
  icon?: IconComponent;
}

/**
 * A short property of a record shown as a word, in a table cell or a card: In use, Unused,
 * Dangling, Built in. Not for run states (StatusBadge) and not for values the user removes (Chip).
 */
export function Tag({ label, tone = 'neutral', icon: Icon }: TagProps) {
  return (
    <span className={`hs-tag hs-tag--${tone}`}>
      {Icon && <Icon className="hs-icon" aria-hidden />}
      {label}
    </span>
  );
}
