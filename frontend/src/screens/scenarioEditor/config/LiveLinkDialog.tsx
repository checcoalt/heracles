import { useState } from 'react';
import {
  Banner,
  Button,
  Dialog,
  FormValidationScope,
  focusFirstError,
  useFormValidator,
} from '../../../components';
import { sameConditioning, type Directions, type LiveLink } from '../../../api/conditioning';
import { useSubmit } from '../../../hooks/useSubmit';
import { conditioningErrors } from '../canvas/links';
import { LinkFacts, LinkFields } from './LinkFields';
import './config.css';

export interface LiveLinkDialogProps {
  link: LiveLink;
  /** Puts these directions in force until Stop, leaving out those to keep; rejects with the backend's reason. */
  onApply: (change: Directions) => Promise<void>;
  onClose: () => void;
}

/**
 * A running wired link's dialog: the conditioning in force, each value with the deployed scenario's
 * under it. Apply now and Back to scenario values act on the running link alone: the scenario keeps
 * its own values. A direction follows the link, whoever changes it, until something is typed in it,
 * and only the typed ones are sent.
 */
export function LiveLinkDialog({ link: { deployed, current }, onApply, onClose }: LiveLinkDialogProps) {
  const [typed, setTyped] = useState<Directions>({});
  const { aToB, bToA } = { aToB: {}, bToA: {}, ...current, ...typed };
  // Apply now was pressed with nothing typed: the button stays, and the dialog says so.
  const [unchanged, setUnchanged] = useState(false);
  const { busy, failure, run } = useSubmit();
  const validator = useFormValidator();
  const errors = { aToB: conditioningErrors(aToB), bToA: conditioningErrors(bToA) };
  const valid = Object.keys(errors.aToB).length + Object.keys(errors.bToA).length === 0;
  const changed = !sameConditioning({ aToB, bToA }, current);
  const altered = !sameConditioning(current, deployed);
  const a = `${deployed.a.node} ${deployed.a.iface}`;
  const b = `${deployed.b.node} ${deployed.b.iface}`;

  const put = (change: Directions) =>
    run(
      () => onApply(change),
      () => {
        setTyped({});
      },
    );
  const apply = () => {
    if (!validator.validate() || !valid) {
      focusFirstError();
      return;
    }
    setUnchanged(!changed);
    if (changed) void put(typed);
  };

  return (
    <Dialog
      open
      size="md"
      title={`Running link ${a} to ${b}`}
      dirty={changed}
      dirtyName={`the running link ${a} to ${b}`}
      busy={busy}
      busyNote="Changing the running link"
      onClose={onClose}
      footer={(requestClose) => (
        <>
          <Button label="Close" onClick={requestClose} />
          <Button
            label="Back to scenario values"
            {...(!altered && { disabledReason: "The link has the scenario's values." })}
            onClick={() => void put({ aToB: deployed.aToB ?? {}, bToA: deployed.bToA ?? {} })}
          />
          <Button label="Apply now" variant="primary" busy={busy} onClick={apply} />
        </>
      )}
    >
      <LinkFacts link={deployed} />
      <h3 className="sc-cfg-sub">Conditioning in force</h3>
      <p className="sc-cfg-hint">
        What each direction does to its frames now; empty is clean. A change lasts until Stop, and the
        scenario keeps its own values.
      </p>
      <p className="sc-cfg-hint" role="status">
        {unchanged && !changed ? 'These values are already in force. ' : ''}
        {altered ? "The link has other values than the scenario's." : "The link has the scenario's values."}
      </p>
      {failure && (
        <Banner tone="danger" live title="The link was not changed.">
          {failure}
        </Banner>
      )}
      <FormValidationScope validator={validator}>
        <LinkFields
          link={deployed}
          aToB={aToB}
          bToA={bToA}
          onChange={(a2b, b2a) => {
            // The direction not edited comes back as it was given
            setTyped((t) => ({
              ...t,
              ...(a2b !== aToB && { aToB: a2b }),
              ...(b2a !== bToA && { bToA: b2a }),
            }));
          }}
          live
          errors={errors}
        />
      </FormValidationScope>
    </Dialog>
  );
}
