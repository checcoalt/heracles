import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { checkedNote, problemAction, problemsWord } from './problems';
import { ProblemsPanel } from './ProblemsPanel';
import { SAMPLE_CHECK } from './sampleProblems';

const [image, plant, , bus] = SAMPLE_CHECK.problems;
if (!image || !plant || !bus) throw new Error('sample problems missing');

describe('problems', () => {
  it('maps each target kind to one action', () => {
    expect(problemAction(image)).toEqual({ kind: 'build', label: 'Build images' });
    expect(problemAction(plant)).toEqual({
      kind: 'configure',
      label: 'Configure',
      target: 'node',
      name: 'plant-1',
      section: 'Plant',
    });
    expect(problemAction(bus)).toEqual({
      kind: 'configure',
      label: 'Configure',
      target: 'bus',
      name: 'can-a',
    });
    expect(
      problemAction({ ...plant, code: 'future_rule', target: { kind: 'scenario', name: 'swat-s1' } }),
    ).toBeUndefined();
    expect(
      problemAction({ ...plant, code: 'secret_unset', section: 'Interfaces', iface: 'wlan0' }),
    ).toMatchObject({ kind: 'configure', name: 'plant-1', section: 'Interfaces', iface: 'wlan0' });
  });

  it('says how many and when', () => {
    expect(problemsWord(1)).toBe('1 problem');
    expect(problemsWord(4)).toBe('4 problems');
    expect(checkedNote(new Date(2026, 11, 14, 9, 5))).toBe('Checked after the last save, 09:05.');
  });
});

describe('ProblemsPanel', () => {
  it('lists each problem with its remedy and runs its action', async () => {
    const onAction = vi.fn();
    const onSelect = vi.fn();
    render(
      <ProblemsPanel
        check={SAMPLE_CHECK}
        onSelect={onSelect}
        onAction={onAction}
        onDeploy={() => undefined}
      />,
    );
    expect(screen.getByText('4 problems block the deploy. Checked after the last save, 10:42.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Configure plant-1' }));
    expect(onAction).toHaveBeenCalledWith(expect.objectContaining({ name: 'plant-1', section: 'Plant' }));
    await userEvent.click(screen.getByRole('button', { name: /plant-1 has no sensor/ }));
    expect(onSelect).toHaveBeenCalledWith(plant);
    // An image is not on the canvas: its text is not a button, only its action is.
    expect(screen.queryByRole('button', { name: /image is not built/ })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Build images' }));
    expect(onAction).toHaveBeenLastCalledWith({ kind: 'build', label: 'Build images' });
  });

  it('moves focus to the first problem when the deploy was refused', () => {
    render(
      <ProblemsPanel
        check={SAMPLE_CHECK}
        deployRefused
        onSelect={() => undefined}
        onAction={() => undefined}
        onDeploy={() => undefined}
      />,
    );
    expect(screen.getByText('Fix these to deploy.')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getAllByRole('listitem')[0]);
  });

  it('offers Deploy once nothing is left', async () => {
    const onDeploy = vi.fn();
    render(
      <ProblemsPanel
        check={{ status: 'done', problems: [] }}
        onSelect={() => undefined}
        onAction={() => undefined}
        onDeploy={onDeploy}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
  });
});
