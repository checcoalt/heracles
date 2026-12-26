import { useEffect, useRef } from 'react';
import './Tooltip.css';

const durationMs = (name: string) =>
  Number.parseFloat(getComputedStyle(document.documentElement).getPropertyValue(name)) || 0;

/** An element with a tooltip; data-tip-when="collapsed" shows it only while its label is hidden. */
const owner = (target: EventTarget | null) =>
  target instanceof Element ? target.closest<HTMLElement>('[data-tip]') : null;

function labelHidden(el: HTMLElement): boolean {
  if (el.dataset.tipWhen !== 'collapsed') return true;
  const label = el.querySelector('.hs-btn__label, .hs-status__label, .hs-segment__label, .hs-sidebar__label');
  return label !== null && label.getBoundingClientRect().width <= 1;
}

/**
 * Writes the trigger's text into the tooltip. With data-tip-dots (color token names, one per line
 * of data-tip, space separated), each line starts with a dot of its color, such as a category's.
 */
function fill(tip: HTMLElement, el: HTMLElement) {
  const lines = (el.dataset.tip ?? '').split('\n');
  const dots = el.dataset.tipDots?.split(' ') ?? [];
  if (dots.length === 0) {
    tip.textContent = lines.join('\n');
    return;
  }
  tip.replaceChildren(
    ...lines.map((text, i) => {
      const line = document.createElement('span');
      line.className = 'hs-tooltip__line';
      const token = dots[i];
      if (token) {
        const dot = document.createElement('span');
        dot.className = 'hs-tooltip__dot';
        dot.style.background = `var(--${token})`;
        line.append(dot);
      }
      line.append(text);
      return line;
    }),
  );
}

/**
 * The one tooltip of the app. Any element with data-tip gets it: after the tooltip delay on hover,
 * at once on keyboard focus. It stays while the pointer is over it, and Esc closes it without
 * moving focus. Mount it once, in the app shell.
 */
export function TooltipLayer() {
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const tip = ref.current;
    if (!tip) return;
    let current: HTMLElement | null = null;
    let showTimer = 0;
    let hideTimer = 0;

    const place = (el: HTMLElement) => {
      const r = el.getBoundingClientRect();
      const t = tip.getBoundingClientRect();
      const gap = Number.parseFloat(getComputedStyle(tip).paddingTop) * 2;
      let top = r.top - t.height - gap;
      if (top < gap) top = r.bottom + gap;
      const left = Math.max(gap, Math.min(r.left + r.width / 2 - t.width / 2, innerWidth - t.width - gap));
      tip.style.transform = `translate(${Math.round(left)}px, ${Math.round(top)}px)`;
    };
    const show = (el: HTMLElement) => {
      if (!labelHidden(el)) return;
      window.clearTimeout(hideTimer);
      current = el;
      // The tooltip takes the theme of the region its trigger sits in.
      const theme = el.closest<HTMLElement>('[data-theme]')?.dataset.theme;
      if (theme) tip.dataset.theme = theme;
      else delete tip.dataset.theme;
      fill(tip, el);
      // Re-open in the top layer so the tooltip paints above any open modal dialog or drawer.
      if (tip.matches(':popover-open')) tip.hidePopover();
      tip.showPopover();
      tip.classList.add('is-open');
      place(el);
    };
    /** Closes the tooltip; `dropPending` also cancels a show still waiting (Esc, blur). */
    const hide = (dropPending = true) => {
      if (dropPending) window.clearTimeout(showTimer);
      tip.classList.remove('is-open');
      if (tip.matches(':popover-open')) tip.hidePopover();
      current = null;
    };

    const onOver = (e: PointerEvent) => {
      if (e.target instanceof Node && tip.contains(e.target)) {
        window.clearTimeout(hideTimer);
        return;
      }
      const el = owner(e.target);
      if (!el || el === current) return;
      window.clearTimeout(showTimer);
      window.clearTimeout(hideTimer);
      showTimer = window.setTimeout(
        () => {
          show(el);
        },
        current ? 0 : durationMs('--duration-tooltip'),
      );
    };
    const onOut = (e: PointerEvent) => {
      const from = owner(e.target);
      if (!from && !(e.target instanceof Node && tip.contains(e.target))) return;
      // Moving onto the trigger's own icon or label is still hovering it.
      if (from && from === owner(e.relatedTarget)) return;
      window.clearTimeout(showTimer);
      hideTimer = window.setTimeout(
        () => {
          hide(false);
        },
        durationMs('--duration-fast') || 100,
      );
    };
    const onFocusIn = (e: FocusEvent) => {
      const el = owner(e.target);
      // The focus may be on a control inside the owner, such as the radio of a segment.
      if (el && e.target instanceof Element && e.target.matches(':focus-visible')) show(el);
    };
    const onFocusOut = (e: FocusEvent) => {
      if (owner(e.target)) hide();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && current) hide();
    };

    document.addEventListener('pointerover', onOver);
    document.addEventListener('pointerout', onOut);
    document.addEventListener('focusin', onFocusIn);
    document.addEventListener('focusout', onFocusOut);
    document.addEventListener('keydown', onKey);
    const onScroll = () => {
      hide();
    };
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.clearTimeout(showTimer);
      window.clearTimeout(hideTimer);
      if (tip.matches(':popover-open')) tip.hidePopover();
      document.removeEventListener('pointerover', onOver);
      document.removeEventListener('pointerout', onOut);
      document.removeEventListener('focusin', onFocusIn);
      document.removeEventListener('focusout', onFocusOut);
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, []);

  // Hidden from screen readers: every trigger already carries the same text as its name or description.
  return <div ref={ref} className="hs-tooltip" popover="manual" aria-hidden />;
}
