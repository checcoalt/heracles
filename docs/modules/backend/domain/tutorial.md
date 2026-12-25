# domain/tutorial

## Purpose

`backend/domain/tutorial` loads the tutorial catalog from the directory named by `[paths] tutorials_dir`: the sections and chapters the tutorial pages list, the Markdown of each chapter, the images that Markdown cites, and the scenario templates the chapters embed. It sits in the domain layer and does only file reads, all of them at startup. The composition root (`cmd/heracles`) calls `Load` and hands the catalog to `orchestration/management`, which serves the sections and each chapter to the tutorial pages, and resolves a template's directory to load it or to copy it into a new scenario. The package imports only [`logging`](../logging.md) from Heracles: it checks that each template has a descriptor, while whether the template is a valid scenario is checked by whoever loads it. `Load` logs one `INFO` summary of what it loaded (sections and chapters) on the logger its caller passes; its callers report its errors.

## Data model

```mermaid
classDiagram
    class Catalog {
        +Sections Section[]
        +Chapter(slug) Chapter, error
        +TemplateDir(id) string, error
    }
    class Section {
        +ID string
        +Title string
        +Description string
        +Chapters Chapter[]
    }
    class Chapter {
        +Slug string
        +Title string
        +Subtitle string
        +Topics string[]
        +Minutes int
        +Markdown string
        +Templates string[]
        +Images map
    }
    Catalog *-- Section
    Section *-- Chapter
```

| Type | Role |
| :--- | :--- |
| `Catalog` | The loaded catalog: sections in reading order, and the directory the templates live under. |
| `Section` | A named group of chapters, as listed in `catalog.yaml`. |
| `Chapter` | One guided example: metadata from `catalog.yaml`, its Markdown, the minutes it takes to read (200 words each, rounded up), the template ids it embeds, in order of appearance, and the bytes of each SVG image it cites, by file name. |
| `ErrTemplateNotFound` | Sentinel for a template id that no chapter embeds. |
| `ErrChapterNotFound` | Sentinel for a chapter slug the catalog does not have. |

The directory has a fixed layout:

```text
catalog.yaml                  sections and their chapters, in reading order
chapters/<section>/<slug>.md  the Markdown of each chapter
chapters/<section>/<name>.svg the diagrams the chapters of the section cite
scenarios/<template>/src/     each template, laid out as a scenario's sources
```

`catalog.yaml` names no files and no templates. A chapter's file follows from its section id and slug. Its templates follow from the fenced blocks with the info string `heracles-scenario` in its Markdown, whose YAML body is `template: <id>`. Section ids, chapter slugs and template ids all follow one rule: lowercase letters and digits, in groups joined by single hyphens.

## Data flows

### Load

```mermaid
flowchart TD
    A["read and decode catalog.yaml, unknown fields refused"] --> B{"for each section"}
    B --> C["check section id: slug rule, unique"]
    C --> D{"for each chapter"}
    D --> E["check slug: slug rule, unique across sections"]
    E --> F["read chapters/section/slug.md"]
    F --> G["extract heracles-scenario blocks"]
    G --> H["check each template id: slug rule, src/scenario.yaml exists"]
    H --> M["read each image the Markdown cites"]
    M --> D
    D -->|done| B
    B -->|done| I["every directory under scenarios/ is embedded by some chapter"]
    I --> J["Catalog"]
    C -->|fails| X["error, no catalog"]
    E -->|fails| X
    F -->|fails| X
    G -->|fails| X
    H -->|fails| X
    M -->|fails| X
    I -->|fails| X
```

`Load` decodes `catalog.yaml` strictly, then reads every chapter in order. It extracts the template ids from the `heracles-scenario` blocks of its Markdown checks that each one has a descriptor, and reads the images it cites. Last, it refuses any template directory no chapter embeds, since no page could reach it. A catalog with no `scenarios/` directory is valid. The first failure stops the load, and the backend does not start with an invalid catalog.

A block is recognized when it is fenced with three backticks, indented or not (as inside a list item). The same template may be embedded by several chapters, and several times by one chapter.

### Template lookup

```mermaid
sequenceDiagram
    participant M as orchestration/management
    participant C as Catalog
    M->>C: TemplateDir(id)
    alt some chapter embeds id
        C-->>M: tutorials_dir/scenarios/id
    else
        C-->>M: ErrTemplateNotFound
    end
```

`TemplateDir` answers only for templates a chapter embeds, so an arbitrary id, including one with path separators, never becomes a path. `management` loads the returned directory as a scenario for the tutorial pages, or copies it when a scenario is created from a template.

### Chapter images

`Load` reads the images each chapter's Markdown cites into `Chapter.Images`, by name. A line that holds only `![alt](name.svg)` cites an image: the name has letters, digits, `.`, `_` and `-`, so it has no path separator and no URL scheme, and names a file next to the chapter. The chapter page shows as diagrams the same lines. A caller names only the chapter, never a file.

Each file is opened with `os.OpenInRoot` on the chapter's section directory, so a symlink that leaves it is refused; a link that stays inside is followed. Two fixed bounds apply, constants rather than configuration keys because the catalog ships with the backend: `maxImageBytes` (512 KiB for one image) and `maxChapterImagesBytes` (2 MiB for one chapter, so the answer stays under the 4 MiB a gRPC client accepts by default). An image that is missing, not a regular file, refused by the root or over a bound refuses the catalog, as a missing template does. The content is not parsed, checked or rewritten: a client that inlines it as markup must sanitize it first, as the chapter page does.

## Boundaries

- **Configuration:** `[paths] tutorials_dir`, described in the [configuration reference](../../../config-reference.md#paths). `Load` uses the value as given.
- **Host resources:** read-only access to the files under `tutorials_dir`: `catalog.yaml`, the chapters, the `scenarios/` listing, each template's `src/scenario.yaml`, and the `.svg` files the chapters cite. Nothing is written.
- **External library:** `gopkg.in/yaml.v3`, for `catalog.yaml` and for the bodies of the blocks.

## Invariants and errors

- After a successful `Load`, every chapter's file was read, every embedded template has a `src/scenario.yaml`, and every directory under `scenarios/` is embedded by at least one chapter.
- Section ids are unique; chapter slugs are unique across the whole catalog, so a slug names one chapter.
- `Load` returns no catalog on error. Errors carry the `tutorial:` prefix and name the offending section, chapter, template or image; file-system errors are wrapped, so `errors.Is(err, fs.ErrNotExist)` holds for a missing file.
- `TemplateDir` fails with `ErrTemplateNotFound`, wrapped with the requested id.
- `Chapter` fails only with `ErrChapterNotFound`, wrapped with the requested slug.
- `Chapter.Images` holds only files directly inside the chapter's section directory that its Markdown cites.
- The catalog's sections are not modified after `Load`, so concurrent readers need no lock.

## Tests

`tutorial_test.go` holds T1 tests over temporary directories: a full load, the template extraction (order, repeats, other fences, indentation), every refusal and `TemplateDir`. `images_test.go` holds the table of the lines that cite an image, each reason an image refuses the catalog, both bounds, and `Chapter` with its reading time. The catalog's T3 surface (`TutorialService`) is tested in `backend/api`, and the shipped catalog is loaded by the `orchestration/management` tests, which also load each of its templates.
