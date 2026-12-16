/** Mermaid's theme variables and the Signal tokens that give them their color. */
const TOKENS = {
  background: '--bg-surface',
  mainBkg: '--bg-raised',
  primaryColor: '--bg-raised',
  primaryTextColor: '--text-primary',
  primaryBorderColor: '--border-control',
  secondaryColor: '--bg-sunken',
  secondaryTextColor: '--text-primary',
  secondaryBorderColor: '--border-control',
  tertiaryColor: '--bg-surface',
  tertiaryTextColor: '--text-primary',
  tertiaryBorderColor: '--border-divider',
  lineColor: '--text-secondary',
  textColor: '--text-primary',
  nodeBorder: '--border-control',
  clusterBkg: '--bg-sunken',
  clusterBorder: '--border-divider',
  edgeLabelBackground: '--bg-surface',
  actorBkg: '--bg-raised',
  actorBorder: '--border-control',
  actorTextColor: '--text-primary',
  actorLineColor: '--text-secondary',
  signalColor: '--text-primary',
  signalTextColor: '--text-primary',
  labelBoxBkgColor: '--bg-raised',
  labelBoxBorderColor: '--border-control',
  labelTextColor: '--text-primary',
  loopTextColor: '--text-primary',
  noteBkgColor: '--bg-sunken',
  noteBorderColor: '--border-divider',
  noteTextColor: '--text-primary',
  activationBkgColor: '--bg-sunken',
  activationBorderColor: '--border-control',
  sequenceNumberColor: '--text-on-accent',
} as const;

export type MermaidThemeVariables = Record<keyof typeof TOKENS | 'fontFamily', string>;

/**
 * Mermaid's theme variables for the theme `el` sits in, read from the Signal tokens as rgb()
 * colors (mermaid computes shades from them, so a var() reference would not do).
 */
export function themeVariables(el: Element): MermaidThemeVariables {
  const probe = document.createElement('span');
  probe.hidden = true;
  el.appendChild(probe);
  const color = (token: string) => {
    probe.style.color = `var(${token})`;
    return getComputedStyle(probe).color;
  };
  const vars = Object.fromEntries(Object.entries(TOKENS).map(([key, token]) => [key, color(token)]));
  const fontFamily = getComputedStyle(el).getPropertyValue('--type-body-family').trim() || 'sans-serif';
  probe.remove();
  return { ...vars, fontFamily } as MermaidThemeVariables;
}
