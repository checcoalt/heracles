import { useCallback, useEffect, useState } from 'react';
import { STORAGE_KEYS } from '../storage/keys';
import { readStored, writeStored } from '../storage/local';

export type ThemeChoice = 'system' | 'dark' | 'light' | 'high-contrast';

const KEY = STORAGE_KEYS.theme;
const CHOICES: readonly ThemeChoice[] = ['system', 'dark', 'light', 'high-contrast'];

/** The saved choice; "system" follows the operating system's light, dark and contrast settings. */
export function savedTheme(): ThemeChoice {
  const v = readStored(KEY);
  return CHOICES.find((c) => c === v) ?? 'system';
}

/** Applies a choice to the document: "system" removes the attribute so the media queries decide. */
export function applyTheme(choice: ThemeChoice): void {
  if (choice === 'system') delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = choice;
}

/** The theme choice, saved across visits. */
export function useTheme(): [ThemeChoice, (choice: ThemeChoice) => void] {
  const [choice, setChoice] = useState<ThemeChoice>(savedTheme);
  useEffect(() => {
    applyTheme(choice);
  }, [choice]);
  const set = useCallback((next: ThemeChoice) => {
    writeStored(KEY, next);
    setChoice(next);
  }, []);
  return [choice, set];
}
