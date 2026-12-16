import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Tag } from '../Tag';
import { TextField } from '../TextField';
import { SettingRow } from './SettingRow';

describe('SettingRow', () => {
  it('shows the words, the key and the control, which keeps its own label', () => {
    render(
      <SettingRow
        label="Stop timeout"
        description="How long a node may take to stop."
        settingKey="deployment.stop_timeout"
        control={<TextField label="Stop timeout" defaultValue="5s" />}
      />,
    );
    expect(screen.getByText('How long a node may take to stop.')).toBeTruthy();
    expect(screen.getByText('deployment.stop_timeout')).toBeTruthy();
    expect(screen.getByRole('textbox', { name: 'Stop timeout' })).toBeTruthy();
  });

  it('marks a draft and shows its tags and footnote', () => {
    const { container } = render(
      <SettingRow
        label="Stop timeout"
        draft
        tags={<Tag label="Unsaved" />}
        control={<TextField label="Stop timeout" defaultValue="10s" />}
        footnote={<span>Saved: 5s</span>}
      />,
    );
    expect(container.firstElementChild?.className).toBe('hs-setting is-draft');
    expect(screen.getByText('Unsaved')).toBeTruthy();
    expect(screen.getByText('Saved: 5s')).toBeTruthy();
  });

  it('leaves out the meta line when there is neither key nor tags', () => {
    const { container } = render(<SettingRow label="Theme" control={<span />} />);
    expect(container.querySelector('.hs-setting__meta')).toBeNull();
  });
});
