/** Moves focus to the first invalid field of the open dialog, once its errors have rendered. */
export function focusFirstError(): void {
  window.requestAnimationFrame(() => {
    document.querySelector<HTMLElement>('dialog[open] [aria-invalid="true"]')?.focus();
  });
}
