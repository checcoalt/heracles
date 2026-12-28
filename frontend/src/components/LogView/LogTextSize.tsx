import { LOG_TEXT_SIZES, useLogTextSize } from '../../hooks/useLogTextSize';
import { saveStored } from '../../hooks/useStored';
import { MinusIcon, PlusIcon } from '../../icons';
import { STORAGE_KEYS } from '../../storage/keys';
import { Button } from '../Button';

/** Two buttons that make the text of every log smaller and larger, remembered in this browser. */
export function LogTextSize() {
  const { step } = useLogTextSize();
  // The buttons stay at the ends, so the keyboard keeps its place.
  const go = (to: number) => () => {
    if (to in LOG_TEXT_SIZES) saveStored(STORAGE_KEYS.logText, String(LOG_TEXT_SIZES[to]));
  };
  return (
    <>
      <Button
        label="Smaller text"
        icon={MinusIcon}
        iconOnly
        variant="ghost"
        size="sm"
        aria-disabled={step === 0}
        onClick={go(step - 1)}
      />
      <Button
        label="Larger text"
        icon={PlusIcon}
        iconOnly
        variant="ghost"
        size="sm"
        aria-disabled={step === LOG_TEXT_SIZES.length - 1}
        onClick={go(step + 1)}
      />
    </>
  );
}
