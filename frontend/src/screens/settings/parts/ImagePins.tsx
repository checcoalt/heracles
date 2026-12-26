import {
  Accordion,
  Banner,
  Button,
  Identifier,
  Table,
  Tag,
  TextField,
  type Column,
} from '../../../components';
import { TrashIcon, UndoIcon, WarningIcon } from '../../../icons';
import { rowId, useSettings } from '../context';
import { entryIds } from '../drafts';
import type { ImageBuildArgs } from '../types';

const IMAGE_LABEL: Record<string, string> = {
  runner: 'Node runner',
  network: 'Network',
  openplc: 'OpenPLC',
  qemu: 'QEMU',
};

/** The keys of an image's build arguments, up to the ARG. */
const buildArgsOf = (image: string) => `deployment.images.${image}.build_args.`;

interface PinRow {
  name: string;
  /** Whether the Dockerfile declares the ARG: an override of one it does not is an error. */
  declared: boolean;
  /** Undefined when the Dockerfile gives no default. */
  defaultValue: string | undefined;
}

/** The table of one image's ARGs: the Dockerfile default and an override field. */
function PinTable({ image }: { image: ImageBuildArgs }) {
  const { value, set, touch, error, snapshot, drafts } = useSettings();
  const prefix = buildArgsOf(image.image);
  const declared = new Set(image.args.map((a) => a.name));
  const extra = entryIds(snapshot.saved, drafts, prefix).filter((n) => !declared.has(n));
  const rows: PinRow[] = [
    ...image.args.map((a) => ({ ...a, declared: true })),
    ...extra.map((name) => ({ name, declared: false, defaultValue: undefined })),
  ];
  const label = IMAGE_LABEL[image.image] ?? image.image;

  const columns: Column<PinRow>[] = [
    { id: 'name', header: 'ARG', cell: (r) => <Identifier value={r.name} />, priority: 'high' },
    {
      id: 'default',
      header: 'Dockerfile default',
      cell: (r) =>
        r.defaultValue === undefined ? (
          <span className="sc-settings__muted">none</span>
        ) : (
          <Identifier value={r.defaultValue} truncate keep={12} copy />
        ),
      priority: 'low',
    },
    {
      id: 'override',
      header: 'Override',
      priority: 'high',
      cell: (r) => {
        const key = prefix + r.name;
        const v = value(key);
        return (
          <div id={rowId(key)} className="sc-settings__pin">
            <TextField
              label={`Override ${r.name}`}
              mono
              placeholder="Dockerfile default"
              value={typeof v === 'string' ? v : ''}
              error={error(key)}
              onChange={(e) => {
                set(key, e.target.value === '' ? null : e.target.value);
              }}
              onBlur={() => {
                touch(key);
              }}
            />
            <span className="sc-settings__pin-tags">
              {!r.declared && (
                <Tag label="Not in the Dockerfile: builds refuse it" tone="danger" icon={WarningIcon} />
              )}
              {drafts.has(key) && <Tag label="Unsaved" />}
              {typeof v === 'string' && v !== '' && r.declared && <Tag label="Overridden" tone="muted" />}
              {typeof v === 'string' && v !== '' && (
                <Button
                  label={r.declared ? `Reset ${r.name} to default` : `Remove ${r.name}`}
                  variant="ghost"
                  size="sm"
                  icon={r.declared ? UndoIcon : TrashIcon}
                  onClick={() => {
                    set(key, null);
                  }}
                />
              )}
            </span>
          </div>
        );
      },
    },
  ];

  if (image.error) {
    return (
      <Banner tone="danger" title={`The ${label} Dockerfile could not be read.`}>
        {`${image.error}. Its pins cannot be shown or overridden until the file is back.`}
      </Banner>
    );
  }
  return (
    <Table
      caption={`${label} build arguments`}
      columns={columns}
      rows={rows}
      rowId={(r) => r.name}
      rowName={(r) => r.name}
      countLabel={(n) => `${String(n)} arguments`}
    />
  );
}

/** Framework image pins: one panel per image Heracles builds. */
export function ImagePins() {
  const { snapshot, value } = useSettings();
  return (
    <section className="sc-settings__section sc-settings__pins" aria-labelledby="sc-pins">
      <h3 className="sc-settings__section-title" id="sc-pins">
        Framework image pins
      </h3>
      <p className="sc-settings__note">
        Each image&apos;s Dockerfile pins its base images and upstream versions. An override replaces one
        default: save it, restart Heracles, then deploy, which rebuilds the image. Clear it to go back to the
        Dockerfile.
      </p>
      <Accordion
        sections={snapshot.images.map((img) => {
          const overrides = img.args.filter((a) => {
            const v = value(buildArgsOf(img.image) + a.name);
            return typeof v === 'string' && v !== '';
          }).length;
          return {
            id: img.image,
            title: IMAGE_LABEL[img.image] ?? img.image,
            aside: img.error
              ? 'Dockerfile not readable'
              : overrides > 0
                ? `${String(overrides)} overridden`
                : `${String(img.args.length)} pins`,
            children: <PinTable image={img} />,
          };
        })}
      />
    </section>
  );
}
