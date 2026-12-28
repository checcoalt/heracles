/** How close to the end, in px, still counts as at the end. */
const SLACK = 8;

/** Whether a scroller shows its end, so that what is added can keep it there. */
export function atEnd(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight < SLACK;
}
