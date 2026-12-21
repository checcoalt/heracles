import { SettingRow, Switch, Tag, ThemePreview, TileChoice } from '../../../components';
import { useKeepNotifications } from '../../../hooks/useKeepNotifications';
import { useSingleKeyShortcuts } from '../../../hooks/useSingleKeyShortcuts';
import { useTheme, type ThemeChoice } from '../../../hooks/useTheme';
import { MonitorIcon } from '../../../icons';

const THEMES = (['system', 'dark', 'light', 'high-contrast'] as const).map((value) => ({
  value,
  label: { system: 'System', dark: 'Dark', light: 'Light', 'high-contrast': 'High contrast' }[value],
  preview: <ThemePreview theme={value} />,
}));

/** The browser preferences the page searches, by label and words. */
export const BROWSER_PREFS = [
  { id: 'theme', label: 'Theme', words: 'theme dark light high contrast colors appearance' },
  { id: 'keep', label: 'Keep notifications until I close them', words: 'notifications toasts keep close' },
  {
    id: 'shortcuts',
    label: 'Single-key shortcuts',
    words: 'keyboard shortcuts single key hotkeys voice speech',
  },
] as const;

const tag = <Tag label="This browser" tone="muted" icon={MonitorIcon} />;

/** Preferences kept in this browser: they apply at once, need no save and work with the backend down. */
export function BrowserPrefs({ only }: { only?: readonly string[] }) {
  const [theme, setTheme] = useTheme();
  const [keep, setKeep] = useKeepNotifications();
  const [singleKey, setSingleKey] = useSingleKeyShortcuts();
  const show = (id: string) => !only || only.includes(id);
  return (
    <div className="sc-settings__section">
      {!only && <h3 className="sc-settings__section-title">This browser</h3>}
      {show('theme') && (
        <div id="setting-theme" className="sc-settings__row">
          <SettingRow
            label="Theme"
            description="System follows the light, dark and contrast settings of your operating system."
            tags={tag}
            stacked
            control={
              <TileChoice
                label="Theme"
                value={theme}
                tiles={THEMES}
                onChange={(v) => {
                  setTheme(v as ThemeChoice);
                }}
              />
            }
          />
        </div>
      )}
      {show('keep') && (
        <div id="setting-keep" className="sc-settings__row">
          <SettingRow
            label="Keep notifications until I close them"
            description="Off: notifications without an action close by themselves after a few seconds."
            tags={tag}
            control={
              <Switch
                label="Keep notifications until I close them"
                defaultChecked={keep}
                onToggle={setKeep}
              />
            }
          />
        </div>
      )}
      {show('shortcuts') && (
        <div id="setting-shortcuts" className="sc-settings__row">
          <SettingRow
            label="Single-key shortcuts"
            description="Off: disables unmodified letter and symbol shortcuts such as /, N, ?, L and drawing tools. Shortcuts with Ctrl or Alt stay on."
            tags={tag}
            control={
              <Switch label="Single-key shortcuts" defaultChecked={singleKey} onToggle={setSingleKey} />
            }
          />
        </div>
      )}
    </div>
  );
}
