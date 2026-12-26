import { useState } from 'react';
import { Button, Dialog, FieldGroup, RadioGroup, TextField, focusFirstError } from '../../../components';
import { SettingsIcon, TrashIcon } from '../../../icons';
import { CAN_BITRATES, DEFAULT_CAN_BITRATE } from '../canvas/links';
import type { SceneBus } from '../topology/TopologyScene';
import './config.css';

export interface BusDialogProps {
  bus: SceneBus;
  /** Its members' CAN interfaces. */
  taps: readonly { node: string; iface: string }[];
  /** Why a name cannot be used; undefined when it can. */
  nameError: (name: string) => string | undefined;
  readOnly?: boolean;
  /** `bitrate` is undefined while nobody chose one. */
  onSave: (next: { name: string; bitrate: number | undefined }) => void;
  /** Delete the bus; its members keep their CAN interfaces. When absent there is no Delete. */
  onDelete?: () => void;
  /** Configure a member: open that node's dialog. */
  onOpenNode?: (name: string) => void;
  onClose: () => void;
}

const LOCKED = 'Stop the scenario to change the bus.';

/** A CAN bus's dialog: its name, its bitrate and its members. A draft until Save. */
export function BusDialog({
  bus,
  taps,
  nameError,
  readOnly = false,
  onSave,
  onDelete,
  onOpenNode,
  onClose,
}: BusDialogProps) {
  const [name, setName] = useState(bus.name);
  const [rate, setRate] = useState(bus.bitrate);
  const [touched, setTouched] = useState(false);
  const dirty = name !== bus.name || rate !== bus.bitrate;
  const error = nameError(name);
  const lock = readOnly ? { disabledReason: LOCKED } : {};

  const save = () => {
    setTouched(true);
    if (error) {
      focusFirstError();
      return;
    }
    onSave({ name, bitrate: rate });
    onClose();
  };

  return (
    <Dialog
      open
      size="sm"
      title={
        <span className="sc-cfg-title">
          CAN bus {bus.name}
          {dirty && (
            <span className="sc-cfg-title__unsaved">
              <span className="sc-cfg-title__dot" aria-hidden />
              Unsaved
            </span>
          )}
        </span>
      }
      dirty={dirty}
      dirtyName={bus.name}
      {...(readOnly ? {} : { onSaveAndClose: save })}
      onClose={onClose}
      footer={
        readOnly
          ? undefined
          : (requestClose) => (
              <>
                {onDelete && (
                  <Button
                    label="Delete bus"
                    icon={TrashIcon}
                    variant="danger"
                    onClick={() => {
                      onDelete();
                      onClose();
                    }}
                  />
                )}
                <Button label="Cancel" onClick={requestClose} />
                <Button label="Save" variant="primary" onClick={save} />
              </>
            )
      }
    >
      <FieldGroup columns={2}>
        <TextField
          label="Name"
          mono
          value={name}
          onChange={(e) => {
            setName(e.target.value.trim());
          }}
          onBlur={() => {
            setTouched(true);
          }}
          error={touched ? error : undefined}
          {...lock}
        />
        <RadioGroup
          inline
          legend="Bitrate"
          options={CAN_BITRATES.map((r) => ({
            value: String(r.value),
            label: r.label,
            ...(readOnly ? { disabledReason: LOCKED } : {}),
          }))}
          value={String(rate ?? DEFAULT_CAN_BITRATE)}
          onChange={(v) => {
            setRate(Number(v));
          }}
        />
      </FieldGroup>
      <h3 className="sc-cfg-sub">Members</h3>
      <ul className="sc-cfg-members">
        {taps.map((t) => (
          <li key={`${t.node}.${t.iface}`}>
            <span className="sc-cfg-mono">
              {t.node} {t.iface}
            </span>
            {onOpenNode && (
              <Button
                label={`Configure ${t.node}`}
                icon={SettingsIcon}
                variant="ghost"
                size="sm"
                onClick={() => {
                  onOpenNode(t.node);
                }}
              />
            )}
          </li>
        ))}
      </ul>
      <p className="sc-cfg-hint">Link or unlink members from their node&apos;s Interfaces tab.</p>
    </Dialog>
  );
}
