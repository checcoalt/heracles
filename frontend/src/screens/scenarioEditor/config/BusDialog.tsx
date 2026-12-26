import { useState } from 'react';
import {
  Button,
  Dialog,
  FieldGroup,
  Menu,
  RadioGroup,
  TextField,
  focusFirstError,
} from '../../../components';
import { PlusIcon, SettingsIcon, TrashIcon } from '../../../icons';
import { CAN_BITRATES, DEFAULT_CAN_BITRATE } from '../canvas/links';
import type { SceneBus } from '../topology/TopologyScene';
import type { End } from '../topology/wiring';
import './config.css';

export interface BusDialogProps {
  bus: SceneBus;
  /** The nodes it can take beside `members`, each with the CAN interface it joins by, one it has or a new one. */
  candidates: (members: readonly End[]) => readonly (End & { isNew: boolean })[];
  /** Why a name cannot be used; undefined when it can. */
  nameError: (name: string) => string | undefined;
  /** Why nothing can change now: the fields are read only, with this reason. */
  locked?: string | undefined;
  /** `bitrate` is undefined while nobody chose one. */
  onSave: (next: Pick<SceneBus, 'name' | 'bitrate' | 'members'>) => void;
  /** Delete the bus; its members keep their CAN interfaces. When absent there is no Delete. */
  onDelete?: () => void;
  /** Configure a member: open that node's dialog. */
  onOpenNode?: (name: string) => void;
  onClose: () => void;
}

/** A CAN bus's dialog: its name, its bitrate and its members. A draft until Save. */
export function BusDialog({
  bus,
  candidates,
  nameError,
  locked,
  onSave,
  onDelete,
  onOpenNode,
  onClose,
}: BusDialogProps) {
  const [name, setName] = useState(bus.name);
  const [rate, setRate] = useState(bus.bitrate);
  const [members, setMembers] = useState(bus.members);
  const [touched, setTouched] = useState(false);
  const dirty = name !== bus.name || rate !== bus.bitrate || members !== bus.members;
  const error = nameError(name);
  const free = locked ? [] : candidates(members);
  const lock = locked ? { disabledReason: locked } : {};

  const save = () => {
    setTouched(true);
    if (error) {
      focusFirstError();
      return;
    }
    onSave({ name, bitrate: rate, members });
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
      {...(locked ? {} : { onSaveAndClose: save })}
      onClose={onClose}
      footer={
        locked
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
            ...lock,
          }))}
          value={String(rate ?? DEFAULT_CAN_BITRATE)}
          onChange={(v) => {
            setRate(Number(v));
          }}
        />
      </FieldGroup>
      <h3 className="sc-cfg-sub">Members</h3>
      <ul className="sc-cfg-members">
        {members.map((t) => (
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
            {!locked && (
              <Button
                label={`Remove ${t.node}`}
                icon={TrashIcon}
                variant="ghost"
                size="sm"
                onClick={() => {
                  setMembers(members.filter((m) => m !== t));
                }}
              />
            )}
          </li>
        ))}
      </ul>
      {free.length > 0 && (
        <Menu
          label="Add member"
          icon={PlusIcon}
          size="sm"
          entries={free.map(({ node, iface, isNew }) => ({
            kind: 'item',
            label: `${node}, ${isNew ? 'new ' : ''}${iface}`,
            onSelect: () => {
              setMembers([...members, { node, iface }]);
            },
          }))}
        />
      )}
    </Dialog>
  );
}
