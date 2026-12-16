# domain/tutorial

## Purpose

`backend/domain/tutorial` loads the tutorial catalog from the directory named by `[paths] tutorials_dir`: the sections and chapters the tutorial pages list, the Markdown of each chapter, the images that Markdown cites, and the scenario templates the chapters embed. It sits in the domain layer and does only file reads: the catalog once, at startup, and a chapter's images each time they are asked for. The composition root (`cmd/heracles`) calls `Load` and hands the catalog to `orchestration/management`, which serves the sections and a chapter's images to the tutorial pages, and resolves a template's directory to load it or to copy it into a new scenario. The package imports only [`logging`](../logging.md) from Heracles: it checks that each template has a descriptor, while whether the template is a valid scenario is checked by whoever loads it. `Load` logs one `INFO` summary of what it loaded (sections and chapters) on the logger its caller passes; its callers report its errors. `ChapterImages` logs on the logger its context carries: a `TRACE` line per call, and one `WARN` for each image it leaves out.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Catalog {
        +Sections Section[]
        -root string
        +ChapterImages(ctx, slug) Image[], error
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
        +Markdown string
        +Templates string[]
        +Images string[]
    }
    class Image {
        +Name string
        +MediaType string
        +Content bytes
    }
    Catalog *-- Section
    Section *-- Chapter
    Catalog ..> Image : reads
```

| Type | Role |
| :--- | :--- |
| `Catalog` | The loaded catalog: sections in reading order, and the directory the templates live under. |
| `Section` | A named group of chapters, as listed in `catalog.yaml`. |
| `Chapter` | One guided example: metadata from `catalog.yaml`, its Markdown, the template ids its Markdown embeds, in order of appearance, and the image references it cites that may be served, each once, in order of first appearance. |
| `Image` | One cited image as read from disk: the reference as the Markdown writes it, the media type (`image/svg+xml`) and the file's bytes, untouched. |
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
    H --> D
    D -->|done| B
    B -->|done| I["every directory under scenarios/ is embedded by some chapter"]
    I --> J["Catalog"]
    C -->|fails| X["error, no catalog"]
    E -->|fails| X
    F -->|fails| X
    G -->|fails| X
    H -->|fails| X
    I -->|fails| X
```

`Load` decodes `catalog.yaml` strictly, then reads every chapter in order. It extracts the template ids from the `heracles-scenario` blocks of its Markdown and checks that each one has a descriptor. Last, it refuses any template directory no chapter embeds, since no page could reach it. A catalog with no `scenarios/` directory is valid. The first failure stops the load, and the backend does not start with an invalid catalog.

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

```mermaid
flowchart TD
    A["ChapterImages(ctx, slug)"] --> B{"chapter known"}
    B -->|no| X["ErrChapterNotFound"]
    B -->|yes| C["open chapters/section as an os.Root inside the tutorials root"]
    C --> D{"for each reference in Chapter.Images"}
    D --> E{"regular file, within both size bounds"}
    E -->|yes| F["append name, image/svg+xml, bytes"]
    E -->|no| G["leave out, WARN once"]
    F --> D
    G --> D
    D -->|done| H["images in order of first appearance"]
```

The server decides which files leave the directory; a caller names only the chapter. `Load` extracts the references from each chapter's Markdown (`imageReferences`, a pure function) and keeps them in `Chapter.Images`. A reference is served when it is the destination of an inline image, `![alt](name.svg)` with an optional quoted title or angle brackets, and the destination is a plain file name ending in `.svg`: letters, digits, `.`, `_` and `-`, starting with a letter or digit. So a path separator, `..`, an absolute path, a URL scheme, a query, a fragment, a percent escape or another extension is never served. Images inside fenced code blocks (backticks or tildes) and code spans are skipped, and so are reference-style images (`![alt][ref]`). A reference cited several times is served once.

The files are read at each call, not at `Load`: startup and memory stay free of the diagrams, and the set of references still matches the Markdown the catalog serves, because both come from the same read of the chapter. When a chapter is edited on disk after startup, its Markdown and its references stay those of startup until the backend restarts, while an image file that changes, disappears or appears under an already cited name is seen at the next call.

The read goes through an `os.Root` opened on the chapter's section directory, itself opened through a root on the tutorials directory, so a symlink that leaves either is refused; a link that stays inside the directory is followed. Two fixed bounds apply, constants rather than configuration keys because the catalog ships with the backend: `maxImageBytes` (512 KiB for one image) and `maxChapterImagesBytes` (2 MiB for one chapter, so the answer stays under the 4 MiB a gRPC client accepts by default). An image that is missing, not a regular file, refused by the root or over a bound is left out and the call still succeeds. Each such image is logged at `WARN` once for the life of the catalog. The content is not parsed, checked or rewritten: a client must show it through an image element and never inline it as markup.

## Boundaries

- **Configuration:** `[paths] tutorials_dir`, described in the [configuration reference](../../../config-reference.md#paths). `Load` uses the value as given.
- **Host resources:** read-only access to the files under `tutorials_dir`: `catalog.yaml`, the chapters, the `scenarios/` listing, each template's `src/scenario.yaml`, and the `.svg` files the chapters cite. Nothing is written.
- **External library:** `gopkg.in/yaml.v3`, for `catalog.yaml` and for the bodies of the blocks.

## Invariants and errors

- After a successful `Load`, every chapter's file was read, every embedded template has a `src/scenario.yaml`, and every directory under `scenarios/` is embedded by at least one chapter.
- Section ids are unique; chapter slugs are unique across the whole catalog, so a slug names one chapter.
- `Load` returns no catalog on error. Errors carry the `tutorial:` prefix and name the offending section, chapter or template; file-system errors are wrapped, so `errors.Is(err, fs.ErrNotExist)` holds for a missing file.
- `TemplateDir` fails with `ErrTemplateNotFound`, wrapped with the requested id.
- `ChapterImages` fails with `ErrChapterNotFound`, wrapped with the requested slug, with the context's error when it is cancelled, and with a wrapped file-system error when the chapter's directory cannot be opened. An image that cannot be served never fails it.
- `ChapterImages` returns only files directly inside the chapter's section directory whose name the chapter's Markdown cited at `Load`.
- The catalog's sections are not modified after `Load`, so concurrent readers need no lock; the record of the images already reported is safe for concurrent use.

## Tests

`tutorial_test.go` holds T1 tests over temporary directories: a full load, the template extraction (order, repeats, other fences, indentation), every refusal and `TemplateDir`. `images_test.go` holds the table of image references (titles, two images, fences, code spans, paths, URLs, queries, other extensions, duplicates) and the `ChapterImages` tests: order, an unknown slug, each reason an image is left out with its single `WARN`, both bounds, the files read at call time, and concurrent calls. The catalog's T3 surface (`TutorialService`) is tested in `backend/api`, and the shipped catalog is loaded by the `orchestration/management` tests, which also require every image it cites to be served.
