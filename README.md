# AudioSort

A modern CLI tool for organizing audiobook collections with automatic metadata fetching.

Built in Go with the [Charm](https://charm.sh) libraries (Bubble Tea, Bubbles, Lip Gloss) for a beautiful terminal experience.

![Go Version](https://img.shields.io/badge/Go-1.26.3+-00ADD8?style=flat&logo=go)
![License](https://img.shields.io/badge/License-MIT-green.svg)

---

## Features

- **Interactive TUI** - Terminal interface with colors, progress bars, and keyboard navigation
- **Parallel Processing** - Fast scanning and metadata fetching using goroutines
- **Multiple Metadata Sources** - Audible, BookInfo, Google Books and Open Library
- **Embedded Tags** - Reads the album/artist tags of your audio files to build better search queries
- **Smart Organization** - Auto-detects the folder layout already used in your library
- **Sidecar Files** - Writes `metadata.opf` (read by AudiobookShelf), a cover image and/or `metadata.json` next to each book
- **Dry Run** - Simulate a run without moving or copying anything
- **Local Caching** - Metadata cached locally for 30 days to avoid redundant API calls

---

## Installation

### From Source

Requires Go 1.26.3 or newer (the version declared in `go.mod`).

```bash
git clone https://github.com/lxwiq/AudioSort.git
cd AudioSort
go build -o audiosort ./cmd/audiosort
```

### From Releases

Download the latest binary from the [Releases](https://github.com/lxwiq/AudioSort/releases) page.

---

## Quick Start

### Interactive Mode (Recommended)

Simply run without arguments to launch the interactive menu:

```bash
./audiosort
```

This opens the main menu where you can:
- **Scan** - Organize your audiobooks
- **Search** - Look up book metadata
- **Config** - View/edit settings
- **Cache** - Manage cached data

### Command Line Mode

Each menu entry is also available as a sub-command that opens the matching screen directly:

```bash
# Scan a directory
./audiosort scan /path/to/audiobooks

# Scan with options (they override the config file for this run only)
./audiosort scan /path/to/audiobooks -o ~/Organized --copy --workers 8

# Print the effective settings (config file, destination, copy/move...) before starting
./audiosort -v scan /path/to/audiobooks

# Search for metadata (quotes are optional)
./audiosort search Harry Potter

# Use another config file
./audiosort --config ~/audiosort-test.yaml scan /path/to/audiobooks

# View help
./audiosort --help
```

Errors (missing or invalid paths, invalid flags, an invalid config file...) are printed to stderr as
`Error: ...` and the command exits with status 1.

---

## Usage Guide

### Main Menu

When you run `./audiosort`, the menu lists:

| Key | Entry | Description |
|-----|-------|-------------|
| `s` or `1` | Scan | Scan and organize audiobooks |
| `f` or `2` | Search | Search for book metadata |
| `c` or `3` | Config | View and manage settings |
| `x` or `4` | Cache | Manage metadata cache |

**Navigation:**
- `↑/↓` or `j/k` - Move up/down
- `Enter` or `Space` - Select option
- `s`, `f`, `c`, `x` (or `1`-`4`) - Quick keys
- `q` - Quit (`Ctrl+C` quits from any screen)

### Scanning Audiobooks

1. Select **Scan** from the menu (or press `s`)
2. Enter the path to your audiobooks folder
   - Use `~` for home directory (e.g., `~/Music/Audiobooks`)
   - Press `Tab` for autocomplete, `Enter` to confirm, `Esc` to cancel
3. Review the detected audiobooks (all of them are selected initially)
4. Adjust the selection, optionally enable dry-run with `d`
5. Press `Enter` and watch the progress!

Books are moved (or copied with `copy_mode`/`--copy`) into the destination folder, which is
`default_output` from the config or the `-o/--output` flag of `audiosort scan`.

**Scan Screen Controls:**
- `↑/↓` or `j/k` - Move up/down
- `Space` - Toggle selection
- `a` - Select/deselect all
- `s` - Mark the selected books as skipped and clear the selection
- `d` - Toggle dry-run
- `Enter` - Process the selected books
- `?` - Show help
- `q` or `Esc` - Back to the menu (exits when started with `audiosort scan`)

#### Dry Run

Press `d` on the scan screen to toggle dry-run. A `DRY RUN` banner is shown while it is on, the
progress screen reads "Simulating (dry run)...", and the summary is headed "DRY RUN — no files were
moved". In dry-run mode metadata is still fetched (and cached) for every selected book, but no audio
file is moved or copied and no sidecar file is written. There is no command-line flag for dry-run;
it is toggled from the scan screen.

### Searching Metadata

1. Select **Search** from the menu (or press `f`), or run `audiosort search [query]`
2. Enter your search query (title, author, ISBN...) and press `Enter`
3. Browse results from the enabled sources with `↑/↓` or `j/k`
4. Press `Enter` on a result to see full details

`Tab` starts a new search; `Esc` (or `q` on the results) goes back.

### Configuration

Settings are stored in `~/.config/audiosort/config.yaml` on every platform (`XDG_CONFIG_HOME` is not
consulted). Use the global `--config <file>` flag to use another file; the config editor then saves to
that file too.

In the **Config** screen: `↑/↓` or `j/k` to move, `Enter` to edit a value, `s` to save, `r` to reset
to the defaults (not saved until you press `s`), `q` or `Esc` to go back.

| Setting | Description | Default |
|---------|-------------|---------|
| `sources` | Metadata sources to query: `audible`, `bookinfo`, `googlebooks`, `openlibrary`. An empty list means all of them | all four, in that order |
| `output_format` | Folder layout preset: `audiobookshelf` or `plex` (see [Folder Structure](#folder-structure)) | `audiobookshelf` |
| `outputs` | Sidecar files to write next to each book: `opf`, `cover`, `json`. An empty list writes none | `[opf, cover]` |
| `default_output` | Destination folder (a leading `~` is expanded) | `~/Audiobooks-organized` |
| `copy_mode` | Copy files instead of moving them | `false` |
| `parallel_workers` | Number of parallel workers (1-32) | `4` |
| `skip_existing` | Skip books whose destination folder already exists, and keep sidecar files already in a book folder (such as your own `cover.jpg` or `metadata.opf`) instead of replacing them | `true` |
| `preferred_language` | Preferred metadata language as a language code (`en`, `fr`, `en-GB`...); also selects the Audible marketplace (`fr` → audible.fr, `de` → audible.de, `en-GB` → audible.co.uk...; `en_GB` and `fr-CA`-style tags work too, a region without a marketplace of its own using its language's) | `fr` |

Example configuration:

```yaml
sources:
  - audible
  - googlebooks
  - openlibrary

output_format: audiobookshelf
outputs:
  - opf
  - cover
default_output: ~/Audiobooks
copy_mode: false
parallel_workers: 4
skip_existing: true
preferred_language: en
```

Keys missing from the file keep their default value. The file is validated when it is loaded and
before it is saved: malformed YAML, unknown keys (usually a typo such as `copy_mod`) and invalid
values are reported with the file path and line number, and AudioSort refuses to start rather than
silently falling back to the defaults. Source, output and format names are case-insensitive.

---

## Output Files

### Sidecar Files

The `outputs` setting selects which files are written into each organized book folder:

| Output | File | Content |
|--------|------|---------|
| `opf` | `metadata.opf` | OPF 2.0 / Dublin Core metadata, as read by AudiobookShelf |
| `cover` | `cover.jpg` (or `cover.png`, `cover.gif`, `cover.webp`) | Cover image downloaded from the metadata source |
| `json` | `metadata.json` | The fetched metadata as JSON |

`metadata.opf` contains `dc:title`, one `dc:creator opf:role="aut"` per author and
`opf:role="nrt"` per narrator, `dc:description` (summary), `dc:language`, `dc:publisher`, `dc:date`
(publication year), `dc:identifier` (ISBN and ASIN, with `opf:scheme`), one `dc:subject` per genre,
and `calibre:series` / `calibre:series_index` meta tags.

The cover is saved with the extension matching its real format (detected from the image bytes).
Downloads get at most 30 seconds, are limited to 10 MiB, and anything that is not a JPEG, PNG,
GIF or WebP image is rejected.

A sidecar file that cannot be written (a failed cover download, a read-only folder...) does not
fail the book, whose audio files are already in place: it is reported as a warning, with the reason,
in the processing summary.

`metadata.json` is a single object with these keys, always in this order:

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
  "source_url": "https://...",
  "source": "audible"
}
```

`title`, `authors`, `narrators` (arrays, possibly empty) and `source` are always present; the other
keys are omitted when empty. The file is UTF-8, indented with two spaces, and ends with a newline.

All sidecar files are written to a temporary file first and then renamed into place, so an interrupted
run never leaves a truncated file behind. They are created with mode `0644` so that a media server
running as another user can read them.

### Folder Structure

AudioSort organizes your books into an `Author/Title` structure by default:

```
Audiobooks/
├── Author Name/
│   ├── Book Title/
│   │   ├── audiofile.mp3
│   │   ├── metadata.opf
│   │   └── cover.jpg
│   └── Another Book/
│       └── ...
└── Another Author/
    └── ...
```

If the destination already contains books, AudioSort samples its folders and reuses the layout it
finds: `Author/Title`, `Author/Series/Title` (books without a series go to `Author/Title`) or `Title`.
Characters that are invalid in file names (`/ \ : * ? " < > |`) are removed or replaced by `-`.
Non-audio files of a book folder (images, `.opf`, `.nfo`, `.txt`, `.json`, `.xml`, `.cue`) are
copied along with it.

The `output_format` value (`audiobookshelf` or `plex`) is stored and editable, but the folder
layout currently always comes from the detection above.

---

## Supported Formats

### Audio Files

AudioSort detects these audio formats (extensions are matched case-insensitively):
- `.mp3`
- `.m4a`
- `.m4b`
- `.flac`
- `.ogg`
- `.wma`

### Metadata Sources

| Source | Config name | Best For |
|--------|-------------|----------|
| **Audible** | `audible` | Audiobooks: narrators, series and position, ASIN (marketplace chosen from `preferred_language`) |
| **BookInfo** | `bookinfo` | Book metadata from the BookInfo.pro API |
| **Google Books** | `googlebooks` | General books, international |
| **Open Library** | `openlibrary` | Open alternative, 20M+ books |

Enabled sources are queried in parallel.

---

## Command Reference

```
Usage:
  audiosort [flags]
  audiosort [command]

Available Commands:
  cache       Manage metadata cache
  completion  Generate the autocompletion script for the specified shell
  config      Manage configuration
  help        Help about any command
  scan        Scan and organize audiobooks
  search      Search for book metadata

Flags:
      --config string          config file (default ~/.config/audiosort/config.yaml)
  -h, --help[=true|false]      help for audiosort
  -v, --verbose[=true|false]   print the effective settings to stderr before starting
      --version[=true|false]   version for audiosort

Use "audiosort [command] --help" for more information about a command.
```

### Scan Command

```bash
audiosort scan <path> [flags]

Flags:
      --copy[=true|false]   copy files instead of moving them; --copy=false forces a move (default: copy_mode from the config)
      --format string       folder layout preset: audiobookshelf|plex (default: output_format from the config)
  -h, --help[=true|false]   help for scan
  -o, --output string       destination directory (default: default_output from the config)
      --workers int         number of parallel workers, 1-32 (default: parallel_workers from the config)
```

Flags only override the config file when they are given. `<path>` must be an existing directory;
`~` is expanded and relative paths are resolved against the current directory.

### Search Command

```bash
audiosort search [query...]
```

### Config and Cache Commands

```bash
audiosort config   # open the settings editor
audiosort cache    # open the cache screen
```

---

## How It Works

### Processing Pipeline

```
┌─────────┐    ┌─────────┐    ┌──────────┐    ┌───────────┐
│  Scan   │───>│  Fetch  │───>│  Detect  │───>│  Organize │
│ folders │    │ metadata│    │  pattern │    │   files   │
└─────────┘    └─────────┘    └──────────┘    └───────────┘
     │              │              │               │
     v              v              v               v
  Find audio    Query APIs    Match existing   Move/copy +
  files in      in parallel   folder structure write sidecar
  directories   + use cache                    files
```

### Caching

- Metadata is cached in `~/.cache/audiosort/metadata.db` (the directory is created on first run)
- Cache entries expire after 30 days
- Use the **Cache** screen (`audiosort cache`) to see statistics, refresh them (`r`) or clear the
  cache (`c`, then confirm with `y`); `q` or `Esc` goes back
- The cache file can only be open in one audiosort at a time. If it cannot be opened (for example
  because another audiosort is running), the scan and cache screens say so and AudioSort carries on
  without the cache

---

## Troubleshooting

### "source directory ... does not exist" / "is not a directory"

Make sure the path exists and is a directory. `~` is expanded, and relative paths are resolved
against the current directory:
```bash
./audiosort scan ~/Music/Audiobooks
./audiosort scan ./Audiobooks
```

### "invalid config file ..."

The message names the file, the line and the problem (unknown key, wrong type, value out of range...).
Fix the file, or point `--config` to another one.

### "No audiobooks found"

AudioSort treats every folder that directly contains audio files as one audiobook. The recommended
structure is one folder per book:
```
Audiobooks/
├── Book 1/
│   └── audio.mp3    # Audio file inside folder
└── Book 2/
    └── audio.m4b
```

Audio files placed directly in the scanned folder are grouped into a single book (the scanned folder
itself):
```
Audiobooks/
├── audio1.mp3       # Files directly in root: treated as one book
└── audio2.mp3
```

### Metadata not found

Try a more specific search query:
- Include author name: `"Harry Potter Rowling"`
- Use ISBN if available
- Try alternative title spellings

---

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

---

## License

MIT License - see [LICENSE](LICENSE) for details.

---

## Acknowledgments

- [Charm](https://charm.sh) - Bubble Tea, Bubbles and Lip Gloss TUI libraries for Go
- [Cobra](https://github.com/spf13/cobra) - CLI framework
- [bbolt](https://github.com/etcd-io/bbolt) - Local caching
- [tag](https://github.com/dhowden/tag) - Reading embedded audio tags
