import { EntryList } from '../../../components';
import { mapEntryErrors } from '../checks';
import { rowId, useSettings } from '../context';
import { useRowState } from '../SettingField';

/** One hardware map as name=value entries. */
function MapEditor({
  map,
  label,
  hint,
  placeholder,
  device,
}: {
  map: string;
  label: string;
  hint: string;
  placeholder: string;
  device: boolean;
}) {
  const { value, set, touch, error } = useSettings();
  const { tags, footnote } = useRowState(map);
  const entries = (value(map) ?? []) as string[];
  const shown = error(map) !== undefined;
  return (
    <div id={rowId(map)} className="sc-settings__row sc-settings__map">
      <EntryList
        label={label}
        noun="entry"
        mono
        optional
        hint={hint}
        placeholder={placeholder}
        values={entries}
        {...(shown ? { errors: mapEntryErrors(entries, device) } : {})}
        onChange={(v) => {
          set(map, v);
        }}
        onBlurEntry={() => {
          touch(map);
        }}
      />
      {(tags.length > 0 || footnote) && (
        <div className="sc-settings__map-foot">
          {tags}
          {footnote}
        </div>
      )}
    </div>
  );
}

/** The host's ports and devices a scenario may attach by logical name. */
export function HardwareMaps() {
  return (
    <section className="sc-settings__section" aria-labelledby="sc-hw-maps">
      <h3 className="sc-settings__section-title" id="sc-hw-maps">
        Ports and devices
      </h3>
      <p className="sc-settings__note">
        Scenarios name a port or a device; this host decides what it is. Only what is listed here can be
        attached, and the list never travels with an exported scenario.
      </p>
      <MapEditor
        map="hardware.ports"
        label="Network ports"
        hint="A logical name, =, then a host interface or wiphy."
        placeholder="e.g. uplink-a=enp3s0"
        device={false}
      />
      <MapEditor
        map="hardware.devices"
        label="Devices"
        hint="A logical name, =, then an absolute device path."
        placeholder="e.g. mcu-a=/dev/ttyACM0"
        device
      />
    </section>
  );
}
