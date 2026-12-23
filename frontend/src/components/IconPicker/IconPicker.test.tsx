import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { loadIconCatalog } from '../../icons';
import { ICON_LIMIT, IconPicker, iconLabel, searchIcons } from './IconPicker';

describe('IconPicker', { timeout: 20_000 }, () => {
  it('names icons for people', () => {
    expect(iconLabel('GlassWater')).toBe('Glass water');
    expect(iconLabel('Building2')).toBe('Building 2');
  });

  it('holds every Lucide icon once, found by name and alias words', async () => {
    const { ICON_CATALOG } = await loadIconCatalog();
    expect(ICON_CATALOG.length).toBeGreaterThan(1000);
    expect(new Set(ICON_CATALOG.map((i) => i.name)).size).toBe(ICON_CATALOG.length);
    expect(searchIcons(ICON_CATALOG, 'glass water').map((i) => i.name)).toContain('GlassWater');
    // Lucide's tags: "water" finds the droplet, not only icons named after water.
    expect(searchIcons(ICON_CATALOG, 'water').map((i) => i.name)).toContain('Droplet');
    expect(searchIcons(ICON_CATALOG, '').length).toBe(ICON_CATALOG.length);
  });

  it('holds the technology logos, found by brand name and stored with the si: prefix', async () => {
    const { LOGO_CATALOG, findIcon } = await loadIconCatalog();
    expect(LOGO_CATALOG.length).toBeGreaterThan(100);
    const docker = searchIcons(LOGO_CATALOG, 'docker');
    expect(docker.map((i) => i.name)).toContain('si:docker');
    expect(docker[0]?.label).toBe('Docker');
    expect(findIcon('si:github')).toBeDefined();
    expect(findIcon('si:no-such-brand')).toBeUndefined();
    expect(iconLabel('si:github')).toBe('GitHub');
  });

  it('shows the chosen icon collapsed, and chooses from the search with the keyboard', async () => {
    const onChange = vi.fn();
    render(<IconPicker label="Icon" value="Zap" onChange={onChange} />);
    const trigger = screen.getByRole('button', { name: 'Icon Zap' });
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    await userEvent.click(trigger);
    const search = await screen.findByRole('combobox', { name: 'Search icons', hidden: true });
    await screen.findByRole('listbox', { name: 'Icons', hidden: true });
    expect(screen.getAllByRole('option', { hidden: true }).length).toBe(ICON_LIMIT);
    await userEvent.type(search, 'glass water');
    await userEvent.keyboard('{Enter}');
    expect(onChange).toHaveBeenCalledWith('GlassWater');
  });

  it('starts from the chosen icon again when the kind changes under a search', async () => {
    const onChange = vi.fn();
    const { ICON_CATALOG } = await loadIconCatalog();
    const found = searchIcons(ICON_CATALOG, 'water');
    const last = found.at(-1)?.name ?? '';
    render(<IconPicker label="Icon" value={last} onChange={onChange} />);
    await userEvent.click(screen.getByRole('button', { name: /^Icon / }));
    const search = await screen.findByRole('combobox', { name: 'Search icons', hidden: true });
    await screen.findByRole('listbox', { name: 'Icons', hidden: true });
    await userEvent.type(search, 'water');
    await userEvent.click(screen.getByRole('radio', { name: 'Symbols', hidden: true }));
    await userEvent.type(search, '{Enter}');
    expect(onChange).toHaveBeenCalledWith(last);
  });
});
