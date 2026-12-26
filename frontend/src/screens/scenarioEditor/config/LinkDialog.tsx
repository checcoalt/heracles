import { useState } from 'react';
import {
  Button,
  Dialog,
  Facts,
  FormValidationScope,
  focusFirstError,
  useFormValidator,
} from '../../../components';
import { LinkFields, sameConditioning } from './LinkFields';
import { conditioningErrors } from '../canvas/links';
import type { SceneLink } from '../topology/TopologyScene';
import type { Conditioning } from '../../../api/conditioning';
import './config.css';

export interface LinkDialogProps {
  link: SceneLink;
  /** While deployed the fields are read only, with the reason. */
  readOnly?: boolean;
  onSave: (aToB: Conditioning, bToA: Conditioning) => void;
  onClose: () => void;
}

/**
 * A wired link's dialog: its two ends and what each direction does to its frames. A draft until
 * Save; closing with changes asks first.
 */
export function LinkDialog({ link, readOnly = false, onSave, onClose }: LinkDialogProps) {
  const initialA = link.aToB ?? {};
  const initialB = link.bToA ?? {};
  const [aToB, setAToB] = useState<Conditioning>(initialA);
  const [bToA, setBToA] = useState<Conditioning>(initialB);
  const [tried, setTried] = useState(false);
  const validator = useFormValidator();
  const dirty = !sameConditioning(aToB, initialA) || !sameConditioning(bToA, initialB);
  const errA = conditioningErrors(aToB);
  const errB = conditioningErrors(bToA);
  const valid = Object.keys(errA).length + Object.keys(errB).length === 0;
  const a = `${link.a.node} ${link.a.iface}`;
  const b = `${link.b.node} ${link.b.iface}`;

  const save = () => {
    setTried(true);
    const controlsValid = validator.validate();
    if (!valid || !controlsValid) {
      focusFirstError();
      return;
    }
    onSave(aToB, bToA);
    onClose();
  };

  return (
    <Dialog
      open
      size="md"
      title={
        <span className="sc-cfg-title">
          Link {a} to {b}
          {dirty && (
            <span className="sc-cfg-title__unsaved">
              <span className="sc-cfg-title__dot" aria-hidden />
              Unsaved
            </span>
          )}
        </span>
      }
      dirty={dirty}
      dirtyName={`the link ${a} to ${b}`}
      {...(readOnly ? {} : { onSaveAndClose: save })}
      onClose={onClose}
      footer={(requestClose) =>
        readOnly ? (
          <Button label="Close" onClick={requestClose} />
        ) : (
          <>
            <Button label="Cancel" onClick={requestClose} />
            <Button label="Save" variant="primary" onClick={save} />
          </>
        )
      }
    >
      <Facts
        rows={[
          ['A', <span className="sc-cfg-mono">{a}</span>],
          ['B', <span className="sc-cfg-mono">{b}</span>],
          ['Medium', 'Ethernet'],
        ]}
      />
      <h3 className="sc-cfg-sub">Conditioning</h3>
      <p className="sc-cfg-hint">What each direction does to its frames; empty is clean.</p>
      <FormValidationScope validator={validator}>
        <LinkFields
          link={link}
          aToB={aToB}
          bToA={bToA}
          onChange={(a2b, b2a) => {
            setAToB(a2b);
            setBToA(b2a);
          }}
          {...(tried && { errors: { aToB: errA, bToA: errB } })}
          readOnly={readOnly}
        />
      </FormValidationScope>
    </Dialog>
  );
}
