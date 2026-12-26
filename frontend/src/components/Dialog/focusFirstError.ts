/**
 * Moves focus to the first invalid field of the open dialog, once its errors have rendered; the closed
 * sections it is in open. A list that lacks an entry marks its Add with data-invalid.
 */
export function focusFirstError(): void {
  window.requestAnimationFrame(() => {
    const field = document.querySelector<HTMLElement>(
      'dialog[open] :is([aria-invalid="true"], [data-invalid] button)',
    );
    for (let d = field?.closest('details'); d; d = d.parentElement?.closest('details')) d.open = true;
    field?.focus();
  });
}
