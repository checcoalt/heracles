import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { checkedNote } from './problems';
import { ProblemsPanel } from './ProblemsPanel';
import { SAMPLE_CHECK } from './sampleProblems';

const [program, plant] = SAMPLE_CHECK.problems;
if (!program || !plant) throw new Error('sample problems missing');

describe('problems', () => {
  it('says when', () => {
    expect(checkedNote(new Date(2026, 11, 14, 9, 5))).toBe('Checked after the last save, 09:05.');
  });
});

describe('ProblemsPanel', () => {
  it('lists each problem with its remedy and runs its action', async () => {
    const onConfigure = vi.fn();
    const onSelect = vi.fn();
    render(
      <ProblemsPanel
        check={SAMPLE_CHECK}
        onSelect={onSelect}
        onConfigure={onConfigure}
        onDeploy={() => undefined}
      />,
    );
    expect(screen.getByText('4 problems block the deploy. Checked after the last save, 10:42.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Configure plant-1' }));
    expect(onConfigure).toHaveBeenCalledWith(plant);
    await userEvent.click(screen.getByRole('button', { name: /plant-1 has no sensor/ }));
    expect(onSelect).toHaveBeenCalledWith(plant);
    // A compiler's lines are part of the problem's text.
    expect(screen.getByRole('button', { name: /does not compile:\s+main\.st:3:7/ })).toBeTruthy();
  });

  it('moves focus to the first problem when the deploy was refused', () => {
    render(
      <ProblemsPanel
        check={SAMPLE_CHECK}
        deployRefused
        onSelect={() => undefined}
        onConfigure={() => undefined}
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
        onConfigure={() => undefined}
        onDeploy={onDeploy}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
  });
});
