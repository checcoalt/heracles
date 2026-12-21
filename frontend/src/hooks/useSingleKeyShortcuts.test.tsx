import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { STORAGE_KEYS } from '../storage/keys';
import { savedSingleKeyShortcuts, useSingleKeyShortcuts } from './useSingleKeyShortcuts';

function Toggle() {
  const [enabled, setEnabled] = useSingleKeyShortcuts();
  return (
    <button
      type="button"
      onClick={() => {
        setEnabled(!enabled);
      }}
    >
      {enabled ? 'on' : 'off'}
    </button>
  );
}

function Observer() {
  const [enabled] = useSingleKeyShortcuts();
  return <output>{enabled ? 'enabled' : 'disabled'}</output>;
}

describe('useSingleKeyShortcuts', () => {
  afterEach(() => {
    localStorage.removeItem(STORAGE_KEYS.singleKeyShortcuts);
  });

  it('defaults to enabled, persists toggles, and syncs sibling consumers', async () => {
    const user = userEvent.setup();
    expect(savedSingleKeyShortcuts()).toBe(true);
    render(
      <>
        <Toggle />
        <Observer />
      </>,
    );
    expect(screen.getByRole('button', { name: 'on' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('enabled');

    await user.click(screen.getByRole('button', { name: 'on' }));
    expect(screen.getByRole('button', { name: 'off' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('disabled');
    expect(savedSingleKeyShortcuts()).toBe(false);

    await user.click(screen.getByRole('button', { name: 'off' }));
    expect(screen.getByRole('button', { name: 'on' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('enabled');
    expect(savedSingleKeyShortcuts()).toBe(true);
  });
});
