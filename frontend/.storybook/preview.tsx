import '@fontsource/geist/latin-400.css';
import '@fontsource/geist/latin-500.css';
import '@fontsource/geist/latin-600.css';
import '@fontsource/geist-mono/latin-400.css';
import '@fontsource/geist-mono/latin-500.css';
import '../src/styles/tokens.css';
import '../src/styles/reset.css';
import '../src/styles/global.css';
import './preview.css';
import type { Decorator, Preview } from '@storybook/react';
import { ToastProvider, TooltipLayer } from '../src/components';
import { applyTheme, type ThemeChoice } from '../src/hooks/useTheme';

const THEMES = [
  { value: 'dark', title: 'Dark' },
  { value: 'light', title: 'Light' },
  { value: 'high-contrast', title: 'High contrast' },
] as const;

/** Applies the toolbar's theme; "all" renders the story once per theme, side by side. */
const withTheme: Decorator = (Story, context) => {
  // The Toast stories bring their own provider, with its own options.
  if (context.parameters.ownToasts === true) return themed(Story, context);
  return <ToastProvider>{themed(Story, context)}</ToastProvider>;
};

/** The story in the toolbar's theme, or once per theme. */
function themed(Story: Parameters<Decorator>[0], context: Parameters<Decorator>[1]) {
  const theme = context.globals.theme as ThemeChoice | 'all';
  if (theme !== 'all') {
    applyTheme(theme);
    return (
      <>
        <Story />
        <TooltipLayer />
      </>
    );
  }
  applyTheme('system');
  return (
    <div className="sb-themes">
      {THEMES.map((t) => (
        <section key={t.value} className="sb-theme" data-theme={t.value} aria-label={`${t.title} theme`}>
          <span className="sb-theme__name">{t.title}</span>
          <Story />
        </section>
      ))}
      <TooltipLayer />
    </div>
  );
}

/** The window classes of the brief, plus the 360 px phone floor. */
const WINDOWS: readonly (readonly [string, string, number])[] = [
  ['compact', 'Compact 360', 360],
  ['medium', 'Medium 600', 600],
  ['expanded', 'Expanded 840', 840],
  ['large', 'Large 1200', 1200],
  ['xlarge', 'Extra large 1600', 1600],
];
const viewports: Record<string, { name: string; styles: { width: string; height: string } }> = {};
for (const [key, name, width] of WINDOWS) {
  viewports[key] = { name, styles: { width: `${String(width)}px`, height: '800px' } };
}

const preview: Preview = {
  decorators: [withTheme],
  globalTypes: {
    theme: {
      description: 'Theme',
      toolbar: {
        title: 'Theme',
        icon: 'contrast',
        items: [{ value: 'system', title: 'System' }, ...THEMES, { value: 'all', title: 'All three' }],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { theme: 'system' },
  parameters: {
    layout: 'padded',
    // Any WCAG 2.2 A/AA axe violation fails the story, in the panel and in the test run.
    a11y: {
      test: 'error',
      options: {
        runOnly: {
          type: 'tag',
          values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'],
        },
      },
    },
    viewport: { options: viewports },
    controls: { expanded: true },
  },
  tags: ['autodocs'],
};

export default preview;
