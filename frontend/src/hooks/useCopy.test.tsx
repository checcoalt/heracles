import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import { CodeBlock, ToastProvider } from '../components';
import { useCopy } from './useCopy';

function Copier() {
  const copy = useCopy();
  return (
    <button
      type="button"
      onClick={() => {
        copy('the log', 'Copied the log.', 'Select it and press Ctrl+C.');
      }}
    >
      Copy
    </button>
  );
}

it('says the text was copied only when the browser took it', async () => {
  const user = userEvent.setup();
  render(
    <ToastProvider>
      <Copier />
    </ToastProvider>,
  );
  vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'));
  await user.click(screen.getByRole('button', { name: 'Copy' }));
  expect((await screen.findAllByText('Copying is blocked.')).length).toBeGreaterThan(0);
  expect(screen.queryAllByText('Copied the log.')).toHaveLength(0);
  await user.click(screen.getByRole('button', { name: 'Copy' }));
  expect((await screen.findAllByText('Copied the log.')).length).toBeGreaterThan(0);
  expect(await navigator.clipboard.readText()).toBe('the log');
});

it('says that it cannot copy where the browser has no clipboard, as over plain http', async () => {
  const user = userEvent.setup();
  vi.stubGlobal('navigator', Object.create(navigator, { clipboard: { value: undefined } }));
  render(
    <ToastProvider>
      <Copier />
      <CodeBlock code="a" caption="YAML" />
    </ToastProvider>,
  );
  for (const button of screen.getAllByRole('button', { name: 'Copy' })) await user.click(button);
  expect((await screen.findAllByText('Copying is blocked.')).length).toBeGreaterThan(0);
  expect(await screen.findByText(/^Copying is blocked. Select the text/)).toBeTruthy();
  vi.unstubAllGlobals();
});
