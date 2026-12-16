import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { DockerLogo } from '../../icons';
import { LoadFailed, StaleNotice } from './LoadFailed';

describe('LoadFailed', () => {
  it('names what did not load, gives the reason and puts focus on Retry', async () => {
    const onRetry = vi.fn();
    render(
      <LoadFailed what="the tutorials" reason="The Heracles backend is not reachable." onRetry={onRetry} />,
    );
    expect(screen.getByText('Could not load the tutorials')).toBeTruthy();
    expect(screen.getByText('The Heracles backend is not reachable.')).toBeTruthy();
    const retry = screen.getByRole('button', { name: 'Retry' });
    expect(retry.matches(':focus')).toBe(true);
    await userEvent.click(retry);
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('names a dependency the backend could not reach, with what to do', () => {
    render(
      <LoadFailed
        what="the Docker resources"
        reason="Permission denied on the Docker socket."
        onRetry={vi.fn()}
        dependency={{ name: 'Docker', icon: DockerLogo, remedy: 'Start Docker, then retry.' }}
      />,
    );
    expect(screen.getByText('Docker is not reachable')).toBeTruthy();
    expect(
      screen.getByText('Permission denied on the Docker socket. Start Docker, then retry.'),
    ).toBeTruthy();
  });
});

describe('StaleNotice', () => {
  it('says what is still shown and from when, and retries', async () => {
    const onRetry = vi.fn();
    render(
      <StaleNotice
        what="the list"
        asOf={new Date(2026, 11, 15, 14, 5)}
        reason="Timed out."
        onRetry={onRetry}
      />,
    );
    expect(screen.getByText('Could not refresh.')).toBeTruthy();
    expect(screen.getByText('Showing the list as of 14:05. Timed out.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });
});
