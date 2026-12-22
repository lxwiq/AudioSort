<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-wordmark-dark.svg">
    <img src="assets/logo-wordmark-light.svg" alt="AudioSort" width="440">
  </picture>
</p>

<p align="center">
  Organize the audiobooks you have and find the ones your library is missing, from the terminal.
</p>

<p align="center">English | <a href="README.fr.md">Français</a></p>

<p align="center">
  <a href="https://github.com/lxwiq/AudioSort/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/lxwiq/AudioSort/release.yml?branch=main&amp;label=tests%20and%20build" alt="Tests and build status on main"></a>
  <a href="https://github.com/lxwiq/AudioSort/releases/latest"><img src="https://img.shields.io/github/v/release/lxwiq/AudioSort" alt="Latest release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/lxwiq/AudioSort" alt="Go version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-MIT-green" alt="MIT licence"></a>
</p>

AudioSort is a single Go binary with two halves. The first one works on its own.

**Organize the files you have.** Point it at a messy folder. It finds the books, reads their tags, looks up the
metadata on Audible, BookInfo, Google Books and Open Library, then moves or copies each book into a clean
`Author/Title` tree, with a cover and a `metadata.opf` file.

**Find what is missing.** It compares your Audiobookshelf library with the Audible catalogue and lists the volumes
missing from the series you own. It can then look for a release that really is the right book, hand it to your
downloader at a measured pace, and give your books readable chapter titles.

| Command | What it does | Needs |
|---|---|---|
| [`audiosort`](#menu) | Interactive menu | |
| [`scan`](#scan) | Organize a folder | |
| [`search`](#search) | Look up the metadata of a book | |
| [`complete`](#complete) | List the missing volumes and books, search for them | Audiobookshelf, ReadMeABook |
| [`latest`](#latest) | Match the newest releases to books you do not have | Audiobookshelf, ReadMeABook, Prowlarr |
| [`queue`](#queue) | Show, send or edit the books waiting to be downloaded | Audiobookshelf, ReadMeABook |
| [`chapters`](#chapters) | Clean the chapter titles of your library | Audiobookshelf |
| [`relay`](#relay) | Give ReadMeABook better search results | Prowlarr, ReadMeABook |

> [!IMPORTANT]
> AudioSort ships no tracker, no account and no content. The last five commands drive servers that you run yourself:
> [Audiobookshelf](https://www.audiobookshelf.org/), [ReadMeABook](https://github.com/kikootwo/ReadMeABook) and
> [Prowlarr](https://prowlarr.com/). You are responsible for downloading only what you have the right to.

## Install

Take the binary of your system from the [latest release](https://github.com/lxwiq/AudioSort/releases/latest). There is
one for Linux and macOS (`amd64`, `arm64`) and for Windows (`amd64`), with a `checksums.txt`.

```bash
curl -fLO https://github.com/lxwiq/AudioSort/releases/latest/download/audiosort-linux-amd64
chmod +x audiosort-linux-amd64
sudo mv audiosort-linux-amd64 /usr/local/bin/audiosort
audiosort --version
```

From version 2.0 on, each binary comes with a signed statement of the commit and workflow that built it, which the
[GitHub CLI](https://cli.github.com/) can check:

```bash
gh attestation verify /usr/local/bin/audiosort --repo lxwiq/AudioSort
```

Or build it yourself, with Go 1.27.5 or newer:

```bash
git clone https://github.com/lxwiq/AudioSort.git
cd AudioSort
go build -o audiosort ./cmd/audiosort
```

The examples below assume that `audiosort` is in your `PATH`.

## Quick start

1. **Choose your language.** It selects the Audible marketplace, and the default is French. Run `audiosort config`,
   edit `preferred_language` (`en`, `de`, `en-GB`...) and press `s` to save.

2. **Scan a folder**, copying rather than moving while you get to know the tool:

   ```bash
   audiosort scan ~/Downloads/audiobooks --output ~/Audiobooks --copy
   ```

3. **Try it dry.** On the list of books, press `d` to turn the dry run on, then `Enter`. The summary tells how many
   books were recognized and what failed. No file is touched.

   <p align="center"><img src="assets/scan.svg" alt="Scan screen: five detected books, all selected, with the dry run turned on" width="760"></p>

4. **Do it for real.** Run the same command again and press `Enter`.

To go further and find the missing books of an Audiobookshelf library, fill in the
[acquisition settings](#settings-for-the-acquisition-commands), then run `audiosort complete`. It prints a list and
changes nothing.

## Commands

`audiosort <command> --help` describes every flag. A command that fails or stops early prints `Error: ...` on stderr and
exits with status 1. A single book that could not be examined is only reported in the results, except by `chapters`,
which exits with 1 when one of its changes failed.

### Menu

`audiosort` alone opens a menu with Scan (`s`), Search (`f`), Config (`c`) and Cache (`x`). Move with the arrows or
`j`/`k`, open with `Enter`, quit with `q`. `Ctrl+C` quits from any screen.

`audiosort config` and `audiosort cache` open those two screens directly: the settings editor, and the statistics of the
metadata cache with a way to clear it.

### scan

```bash
audiosort scan ~/Downloads/audiobooks                         # to default_output
audiosort scan ~/Downloads/audiobooks -o ~/Audiobooks --copy  # flags override the config for this run
audiosort -v scan ~/Downloads/audiobooks                      # print the effective settings first
```

| Flag | Meaning |
|---|---|
| `-o`, `--output` | Destination folder |
| `--copy` | Copy instead of moving. `--copy=false` forces a move |
| `--workers` | Books processed at the same time, 1 to 32 |

All the books found are selected at first.

| Key | Action |
|---|---|
| `Space` | Select or deselect a book |
| `a` | Select or deselect all of them |
| `s` | Mark the selected books as skipped |
| `d` | Dry run on or off |
| `Enter` | Process the selected books |
| `?` | Help |
| `q`, `Esc` | Back |

### search

```bash
audiosort search the lighthouse keeper
```

Results come from all the enabled sources. `Enter` shows the details of a book, `Tab` starts a new search. Quotes are
optional.

### complete

```bash
audiosort complete                      # list the missing books, change nothing
audiosort complete --sources library    # only the series you already have
audiosort complete --search --max 30    # search for 30 of them, queue the safe matches
```

| Flag | Default | Meaning |
|---|---|---|
| `--sources` | all four | Where to look: `library` (other volumes of the series you own), `popular`, `new`, `categories` (those chosen in ReadMeABook) |
| `--search` | off | Search the trackers and put the safe matches in the queue |
| `--max` | `120` | Books searched per run |
| `--pages` | `3` | Catalogue pages read per shelf |

This is what the program prints for a small demo library of invented books:

```console
$ audiosort complete --search
RESULT     ASIN        BOOK                 AUTHOR        RELEASE OR REASON
queued     B0DEMO0003  The Drowned Library  Mira Solberg  M4B 283 MB The.Salt.Road.T03.The.Drowned.Library.Solberg.M4B
queued     B0DEMO0006  Glass Harbour        Tobi Okafor   MP3 370 MB Tobi.Okafor.Glass.Harbour.MP3.96kbps
not found  B0DEMO0004  A Map of Salt        Mira Solberg  nothing safe on the trackers
not found  B0DEMO0005  The Last Causeway    Mira Solberg  nothing safe on the trackers

4 missing books, not counting 0 already in the queue and 0 searched recently without success. 0 series skipped.
4 books searched: 2 queued, 2 not found, 0 with a title too vague to search, 0 errors.
2 books in the queue, nothing downloaded yet. Run "audiosort queue --send" to send them.
```

The demo trackers did offer something for the last two: an MP3 too small for eleven hours of audio at its advertised
bitrate, and a release with a single seeder. Both were refused.

The other volumes of a series are only found for library books that have an ASIN, so match your books in Audiobookshelf
first. A missing book that belongs to a series brings the whole series. A search takes time on purpose: AudioSort waits 12
seconds between two queries to spare the trackers. Books searched without success are left alone for two weeks.

### latest

```bash
audiosort latest           # list the new releases of books you do not have
audiosort latest --queue   # queue them, and remember the releases seen
audiosort latest --all     # examine again the releases already seen
```

It reads the newest releases of the indexers in `feed_indexers` through Prowlarr and finds the catalogue entry of each.
A release still short of seeders is not remembered, so the next `latest --queue` looks at it again.

### queue

```bash
audiosort queue                       # what is waiting
audiosort queue --send                # send what fits now, then exit
audiosort queue --remove B0EXAMPLE1   # drop a book
```

`--send` hands books to ReadMeABook until `max_active` downloads are in progress, or `max_active_mp3` for MP3 releases.
It never waits: the rest stays in the queue for the next run, so it is a good fit for cron. A book that ReadMeABook does
not confirm stays too, and leaves the queue after 3 failed attempts.

Showing the queue needs no configuration, and works while a long search is filling it.

### chapters

```bash
audiosort chapters                          # show the changes for the whole library
audiosort chapters ITEM_ID                  # for one book, the last part of its address in Audiobookshelf
audiosort chapters --apply                  # write them to Audiobookshelf
audiosort chapters --restore all            # put back what was there before
```

Titles are cleaned of track numbers, release tags and repeated book titles. When Audible publishes the chapters of the
same recording, those are used. A title that is only a number follows the language of the book: `Chapter 3`, `Chapitre 3`,
`Kapitel 3`. What audio files contain never changes.

| Flag | Meaning |
|---|---|
| `--apply` | Make the changes. Without it, every job only shows them |
| `--rename-files` | Also rename the files of the books made of several files, after their chapters |
| `--repair` | Also remove ghost entries, rescan incomplete books and drop duplicate tracks |
| `--restore` | Put back the previous chapters and file names of one book, or of `all` |

`--rename-files` and `--repair` need `acquire.library_path`, the library folder as this machine sees it. Details in
[docs/chapters.md](docs/chapters.md).

### relay

```bash
audiosort relay                              # listens on 127.0.0.1:9697
audiosort relay --listen 127.0.0.1:9800 --min-seeders 1
```

A small HTTP server between ReadMeABook and Prowlarr. For each search, it adds one without the volume number, also looks
in the books category for misfiled audio releases, and drops dead torrents and packs. Point ReadMeABook at the relay
instead of Prowlarr and keep the same API key.

It adds no authentication and speaks plain HTTP, so keep it on `127.0.0.1` or on a private network. Setup and a systemd
unit are in [docs/relay.md](docs/relay.md).

## Configuration

Settings live in `~/.config/audiosort/config.yaml`, or in the file given with `--config`. You can edit them from
`audiosort config`. Every key is optional. A typo or an invalid value stops the program with the file, the line and the
problem, it is never replaced by a default behind your back.

| Key | Default | Meaning |
|---|---|---|
| `preferred_language` | `fr` | Language of the metadata, the Audible marketplace and the books to look for |
| `default_output` | `~/Audiobooks-organized` | Destination folder |
| `copy_mode` | `false` | Copy the files instead of moving them |
| `skip_existing` | `true` | Skip a book whose folder already exists, keep the sidecar files already there |
| `outputs` | `[opf, cover]` | Files written next to each book: `opf`, `cover`, `json` |
| `sources` | all four | `audible`, `bookinfo`, `googlebooks`, `openlibrary`, in order of preference |
| `parallel_workers` | `4` | 1 to 32 |

### Settings for the acquisition commands

```yaml
preferred_language: en

acquire:
  audiobookshelf_url: https://books.example.com
  readmeabook_url: https://requests.example.com
  prowlarr_url: https://prowlarr.example.com   # for "latest" and "relay"
  feed_indexers: [1]                           # Prowlarr indexer IDs, for "latest"
  library_path: /srv/audiobooks                # for "chapters --rename-files" and "--repair"
```

Secrets are only read from the environment, never from the config file:

| Variable | Needed by |
|---|---|
| `AUDIOSORT_ABS_TOKEN` | `complete`, `latest`, `queue --send`, `chapters` |
| `AUDIOSORT_RMAB_USER`, `AUDIOSORT_RMAB_PASSWORD` | `complete`, `latest`, `queue --send` |
| `AUDIOSORT_PROWLARR_KEY` | `latest` |

`relay` needs none of them: it forwards the key that its client sends.

A command that lacks a setting names it and stops before contacting anything. The other `acquire` keys (minimum
seeders, series size limit, pace, capacity, excluded books) have sensible defaults. They are all described in the
[configuration reference](docs/configuration.md).

## Run it on a schedule

Cron does not read your shell profile, so keep the secrets in a file that only you can read, for example
`~/.config/audiosort/env`, after `chmod 600`:

```sh
export AUDIOSORT_ABS_TOKEN='...'
export AUDIOSORT_RMAB_USER='...'
export AUDIOSORT_RMAB_PASSWORD='...'
export AUDIOSORT_PROWLARR_KEY='...'
```

Then, with the full path of the binary:

```cron
# m   h    dom mon dow  command
*/15  *    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort queue --send     >> "$HOME/audiosort.log" 2>&1
5     */6  *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort latest --queue   >> "$HOME/audiosort.log" 2>&1
20    3    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort complete --search >> "$HOME/audiosort.log" 2>&1
50    5    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort chapters --apply >> "$HOME/audiosort.log" 2>&1
```

Runs of `complete`, `latest`, `queue --send` and `queue --remove` never overlap: the second one says that another is running
and stops, so a long search delays the next send. The queue is saved after each step, so an interrupted run loses nothing.

## How a release is judged safe

Downloading the wrong book is worse than finding none, so AudioSort refuses whenever it has a doubt. A release is only
kept when all of this is true:

- its name contains the significant words of the book title, and at least one of the author or the series;
- nothing in its name points to another volume of the series, and it gives the right part number when a book is split in
  parts;
- it is not a pack, a complete edition or a range of volumes;
- it is not marked as being in another language only;
- its size fits the length of the book, and so does the bitrate in its name, if any;
- it has at least `min_seeders` seeders;
- it was not already chosen for another book.

Among those, an M4B wins over an MP3, then the most seeders. A book whose title is only the name of its series is never
searched, because nothing would tell its volumes apart. Books in another language, abridged versions and very short
ones are left out from the start.

It will miss some releases. That is the intended trade. The rules know the usual words of French, English and German
releases, and the main ones in Spanish, Italian, Portuguese and Dutch. A release that says nothing about its language is
accepted, so look at the queue before you send it if your trackers are international. The full rules, the reason for each
and the known limits are in [docs/matching.md](docs/matching.md).

## What is safe by default

| Command | Without a flag | What changes something |
|---|---|---|
| `scan` | **Moves files** once you press `Enter` | `d` for a dry run, `--copy` to keep the originals |
| `search` | Reads only | |
| `complete` | Lists | `--search` queries the trackers and fills the local queue |
| `latest` | Lists | `--queue` fills the local queue |
| `queue` | Lists | `--send` starts downloads, `--remove` edits the queue |
| `chapters` | Shows the changes | `--apply` writes to Audiobookshelf, and renames files with `--rename-files`. `--restore` undoes it |
| `relay` | Answers searches | It only passes on what its clients ask |

`scan` never overwrites an audio file. A move across disks is a verified copy, and the original is only deleted once the
whole book is in place. When one file of a book fails, the others are put back.

`chapters` keeps the previous chapters and file names before it writes anything, so `--restore` can put them back. The
repairs made by `--repair` are not undone. They only touch the database of Audiobookshelf, never your files.

## Output

```
Audiobooks/
└── Author Name/
    └── Book Title/
        ├── audiofile.mp3
        ├── metadata.opf
        └── cover.jpg
```

If the destination already holds a library, its layout is detected and reused (`Author/Title`, `Author/Series/Title` or
`Title`). Audio formats: `mp3`, `m4a`, `m4b`, `flac`, `ogg`, `wma`. The content of the sidecar files and the naming
rules are in [docs/output-files.md](docs/output-files.md).

AudioSort keeps a metadata cache in `~/.cache/audiosort/` for 30 days, and the queue, search history and original
chapters in `~/.local/state/audiosort/`. Only you can read that second folder. Do not share it: a queued release can hold
a download link with a personal key.

## Upgrading from 1.x

- **New:** the commands `complete`, `latest`, `queue`, `chapters` and `relay`, and the `acquire` section of the config
  file. `scan`, `search`, `config` and `cache` work as before, and nothing contacts your servers until you fill in that
  section.
- **Config:** a file saved by 1.x still loads, with a warning about `output_format` (see below). A file edited by hand may
  be refused, because unknown keys and invalid values, once ignored, are now errors that name the line or the setting.
- **Removed:** the `output_format` key and `scan --format`. They never had any effect: the folder layout is
  [detected](docs/output-files.md#folder-layout), and the `outputs` key chooses the sidecar files. Remove the key
  from your config file to silence the warning. A script that passes `--format` has to drop it.
- **`scan`:** `--config` and the `parallel_workers` key, once ignored, are now followed. An existing audio file is never
  overwritten.
- **Building from source** needs Go 1.27.5 instead of 1.26.3. The published binaries need nothing.

## Troubleshooting

**`invalid config file ...`** The message names the file, the line and the problem. Fix it, or use another file with
`--config`.

**`... needs settings that are missing`** The message lists the config keys and the environment variables to fill in.
Run the command with `-v` to see which ones it found.

**No audiobooks found.** Every folder that directly contains audio files is one book, and files placed directly in the
scanned folder make a single book. Check the path and the formats above.

**A book is skipped.** Its destination folder already exists. Set `skip_existing: false` to process it anyway.

**No metadata, or the wrong book.** AudioSort searches with the album and artist tags, or with the folder name. Fix
those, or check with `audiosort search` what the sources know about the title. Also check `preferred_language`.

**The cache cannot be opened.** Another AudioSort is probably running. It works without the cache in the meantime.

**`complete --search` finds nothing for a book you can see on a tracker.** Read
[why a release is refused](docs/matching.md). The same book is searched again after two weeks.

## Development

```bash
go build ./...
go test -race ./...
go vet ./...
golangci-lint run
```

| Path | Role |
|---|---|
| `cmd/audiosort`, `internal/cli` | Entry point and commands |
| `internal/tui` | Terminal screens, with [Bubble Tea](https://github.com/charmbracelet/bubbletea) |
| `internal/core`, `internal/metadata`, `internal/output`, `internal/cache` | Organizing: scan, metadata, sidecar files, cache |
| `internal/release` | Matching rules, pure functions |
| `internal/acquire`, `internal/chapters`, `internal/relay` | Missing books and queue, chapter titles, search relay |
| `internal/abs`, `internal/readmeabook`, `internal/prowlarr` | Clients of the three servers |

Issues and pull requests are welcome. Tests never use the network: servers are replaced by `httptest`.

A push to `main` publishes a release once the tests, the linter and the vulnerability check pass. The version follows the
commit messages: `feat:` raises the minor number, `feat!:` or a `BREAKING CHANGE:` footer the major one, anything else the
patch.

## Licence

[MIT](LICENSE).

Built with [Bubble Tea, Bubbles and Lip Gloss](https://charm.sh), [Cobra](https://github.com/spf13/cobra),
[bbolt](https://github.com/etcd-io/bbolt) and [tag](https://github.com/dhowden/tag).
