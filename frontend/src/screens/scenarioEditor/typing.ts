/** Whether a key press belongs to a field the person is typing in, so shortcuts leave it alone. */
export function typing(e: { target: EventTarget | null }): boolean {
  const t = e.target;
  return t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName));
}
