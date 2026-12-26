import { useRef } from 'react';
import { Button, EntryList, FieldGroup, TextField } from '../../../components';
import { AlertIcon, PlusIcon, TrashIcon } from '../../../icons';
import { randomSecret } from '../../../format/secrets';
import type { BgpNeighborConfig } from './configTypes';
import { NumberText } from './NumberText';
import type { NetworkForm } from './RuleTable';
import { SecretField } from './SecretField';

const EMPTY_NEIGHBOR: Omit<BgpNeighborConfig, 'id'> = {
  address: '',
  asn: '',
  password: '',
  prefixesIn: [],
  prefixesOut: [],
  maxPrefix: '',
};

/** The routers BGP exchanges routes with, a group of fields each. */
export function BgpNeighbors({
  form,
  neighbors,
  onChange,
}: {
  form: NetworkForm;
  neighbors: readonly BgpNeighborConfig[];
  onChange: (next: readonly BgpNeighborConfig[]) => void;
}) {
  const addRef = useRef<HTMLDivElement>(null);
  const missing = form.errorOf('network.bgp.neighbors');
  const update = (id: string, change: Partial<BgpNeighborConfig>) => {
    onChange(neighbors.map((x) => (x.id === id ? { ...x, ...change } : x)));
  };
  return (
    <>
      {neighbors.map((x) => (
        <FieldGroup key={x.id} legend={x.address ? `Neighbor ${x.address}` : 'New neighbor'}>
          <FieldGroup columns={2}>
            <TextField
              label="Neighbor address"
              mono
              value={x.address}
              placeholder="e.g. 10.10.0.2"
              onChange={(e) => {
                update(x.id, { address: e.target.value.trim() });
              }}
              onBlur={() => {
                form.blur(`network.bgp.${x.id}.address`);
              }}
              error={form.errorOf(`network.bgp.${x.id}.address`)}
            />
            <NumberText
              form={form}
              id={`bgp.${x.id}.asn`}
              label="Remote AS"
              value={x.asn}
              onChange={(asn) => {
                update(x.id, { asn });
              }}
            />
          </FieldGroup>
          <SecretField
            label="Session password"
            clearable
            value={x.password}
            onChange={(password) => {
              update(x.id, { password });
            }}
          />
          <EntryList
            label="Accept only"
            noun="prefix"
            mono
            optional
            placeholder="10.20.0.0/24"
            hint="Prefixes taken from this neighbor; none listed takes them all."
            values={x.prefixesIn}
            onChange={(prefixesIn) => {
              update(x.id, { prefixesIn });
            }}
          />
          <EntryList
            label="Announce only"
            noun="prefix"
            mono
            optional
            placeholder="10.10.0.0/24"
            hint="Prefixes sent to this neighbor; none listed sends them all."
            values={x.prefixesOut}
            onChange={(prefixesOut) => {
              update(x.id, { prefixesOut });
            }}
          />
          <NumberText
            form={form}
            id={`bgp.${x.id}.maxPrefix`}
            label="Prefix limit"
            optional
            value={x.maxPrefix}
            hint="The session ends when the neighbor announces more."
            onChange={(maxPrefix) => {
              update(x.id, { maxPrefix });
            }}
          />
          <Button
            label={`Remove ${x.address || 'this neighbor'}`}
            icon={TrashIcon}
            variant="ghost"
            size="sm"
            onClick={() => {
              onChange(neighbors.filter(({ id }) => id !== x.id));
              requestAnimationFrame(() => addRef.current?.querySelector('button')?.focus());
            }}
          />
        </FieldGroup>
      ))}
      {missing && (
        <p className="hs-field__error" role="alert">
          <AlertIcon className="hs-icon" aria-hidden />
          {missing}
        </p>
      )}
      <div ref={addRef} data-invalid={missing ? true : undefined}>
        <Button
          label="Add neighbor"
          icon={PlusIcon}
          size="sm"
          onClick={() => {
            onChange([...neighbors, { ...EMPTY_NEIGHBOR, id: randomSecret(8) }]);
            // Its fields are the group right before the button.
            requestAnimationFrame(() =>
              addRef.current?.previousElementSibling?.querySelector('input')?.focus(),
            );
          }}
        />
      </div>
    </>
  );
}
