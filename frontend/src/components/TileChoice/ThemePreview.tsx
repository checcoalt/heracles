import './ThemePreview.css';

export interface ThemePreviewProps {
  /** system shows dark and light side by side, since the operating system picks one. */
  theme: 'system' | 'dark' | 'light' | 'high-contrast';
}

/** A miniature window drawn with one theme's own tokens: canvas, a panel, text lines, an accent. */
function Window({ theme }: { theme: string }) {
  return (
    <span className="hs-theme-preview__window" data-theme={theme}>
      <span className="hs-theme-preview__side" />
      <span className="hs-theme-preview__body">
        <span className="hs-theme-preview__line hs-theme-preview__line--title" />
        <span className="hs-theme-preview__line" />
        <span className="hs-theme-preview__line hs-theme-preview__line--short" />
        <span className="hs-theme-preview__accent" />
      </span>
    </span>
  );
}

/** A small picture of a theme, for a theme chooser; decorative, so the caller names it. */
export function ThemePreview({ theme }: ThemePreviewProps) {
  return (
    <span
      className={theme === 'system' ? 'hs-theme-preview hs-theme-preview--split' : 'hs-theme-preview'}
      aria-hidden
    >
      {theme === 'system' ? (
        <>
          <Window theme="dark" />
          <Window theme="light" />
        </>
      ) : (
        <Window theme={theme} />
      )}
    </span>
  );
}
