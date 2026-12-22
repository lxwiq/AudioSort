# Output files and folder layout

This page describes what `audiosort scan` writes.

## Folder layout

New libraries use `Author/Title`:

```
Audiobooks/
├── Author Name/
│   ├── Book Title/
│   │   ├── audiofile.mp3
│   │   ├── metadata.opf
│   │   └── cover.jpg
│   └── Another Book/
└── Another Author/
```

If the destination already contains books, AudioSort samples its folders and reuses the layout it finds:
`Author/Title`, `Author/Series/Title` (a book without a series goes to `Author/Title`) or `Title`.

Names are made safe for every common filesystem. `/`, `\` and `:` become `-`, the characters `* ? " < > |` are
removed, leading and trailing dots and spaces are trimmed, and very long names are cut.

The other files at the top of a book folder (images, `.opf`, `.nfo`, `.txt`, `.json`, `.xml`, `.cue`) are copied along
with it.

## What counts as a book

Every folder that directly contains audio files is one book. Sub-folders named like discs or parts (`CD1`, `Disc 2`,
`Part 01`) belong to the book above them. Audio files placed directly in the scanned folder are grouped into a single
book.

Recognized extensions, in any case: `.mp3`, `.m4a`, `.m4b`, `.flac`, `.ogg`, `.wma`. Hidden files, NAS bookkeeping
folders such as `@eaDir`, recycle bins and symlinked folders are ignored.

## Sidecar files

The `outputs` [setting](configuration.md#organizing) selects them.

| Output | File | Content |
|---|---|---|
| `opf` | `metadata.opf` | OPF 2.0 / Dublin Core metadata, read by Audiobookshelf |
| `cover` | `cover.jpg`, `.png`, `.gif` or `.webp` | Cover image from the metadata source |
| `json` | `metadata.json` | The same metadata as JSON |

They are written to a temporary file and renamed into place, so an interrupted run never leaves a truncated file. Their
mode is `0644`, so that a media server running as another user can read them. With `skip_existing: true`, the default,
a file you already have is kept.

A sidecar that cannot be written (failed cover download, read-only folder) does not fail the book, whose audio files
are already in place. It is reported as a warning in the summary, with the reason.

### metadata.opf

| Element | Content |
|---|---|
| `dc:title`, `dc:description`, `dc:language`, `dc:publisher` | As their names say |
| `dc:creator` with `opf:role="aut"` | One per author |
| `dc:creator` with `opf:role="nrt"` | One per narrator |
| `dc:date` | Publication year |
| `dc:identifier` with `opf:scheme` | ISBN and ASIN |
| `dc:subject` | One per genre |
| `calibre:series`, `calibre:series_index` | Series and position |

### cover

The extension follows the real format, detected from the image bytes. A download takes at most 30 seconds and 10 MiB,
and anything that is not a JPEG, PNG, GIF or WebP image is refused.

### metadata.json

A single object, keys always in this order:

```json
{
  "title": "Dune",
  "authors": ["Frank Herbert"],
  "narrators": ["Scott Brick"],
  "series": "Dune",
  "series_position": "1",
  "summary": "...",
  "publisher": "...",
  "publish_year": "1965",
  "language": "en",
  "genres": ["Science Fiction"],
  "isbn": "...",
  "asin": "...",
  "cover_url": "https://...",
  "source": "audible"
}
```

`title`, `authors`, `narrators` (arrays, possibly empty) and `source` are always present. The other keys are left out
when empty. The file is UTF-8, indented with two spaces, and ends with a newline.
