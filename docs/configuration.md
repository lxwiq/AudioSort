# Configuration reference

AudioSort reads one YAML file and a few environment variables. The file holds the settings, the environment
holds the secrets.

## Where the file lives

`~/.config/audiosort/config.yaml` on every platform. `XDG_CONFIG_HOME` is not consulted. The global flag
`--config <file>` selects another file, and the settings editor (`audiosort config`) then saves to that file too.

You do not need a file to start: without one, the defaults below apply.

## Rules

- A key missing from the file keeps its default value.
- The file is checked when it is loaded and before it is saved. Malformed YAML, unknown keys (usually a typo such
  as `copy_mod`) and invalid values are reported with the file path and, for syntax and type errors, the line
  number. AudioSort then refuses to start rather than fall back to the defaults without telling you.
- Source and output names are case-insensitive.
- Command-line flags override the file for one run and never change it.
- Files written by older versions still load: the `bnf` source is dropped, and `output_format`, which never had any effect,
  is ignored with a warning.

## Organizing

| Key | Default | Meaning |
|---|---|---|
| `sources` | `[audible, bookinfo, googlebooks, openlibrary]` | Metadata sources, in order of preference. An empty list means all of them. |
| `outputs` | `[opf, cover]` | Files written next to each book: `opf`, `cover`, `json`. An empty list writes none. See [output files](output-files.md). |
| `default_output` | `~/Audiobooks-organized` | Destination folder. A leading `~` is expanded. |
| `copy_mode` | `false` | Copy the files instead of moving them. |
| `parallel_workers` | `4` | Books processed at the same time, 1 to 32. |
| `skip_existing` | `true` | Skip a book whose destination folder already exists, and keep the sidecar files already in a book folder (your own `cover.jpg` or `metadata.opf`). |
| `preferred_language` | `fr` | Language code: `en`, `fr`, `de`, `en-GB`... See below. |

`preferred_language` is used in both halves of the program:

- it selects the Audible marketplace used for metadata, see the table below. `en_GB` is accepted too, and a region
  without a marketplace of its own, such as `fr-CA`, uses the one of its language;
- the other sources favour that language: BookInfo prefers its editions, Google Books lists its books first, and Open
  Library reports it when the work exists in it;
- the acquisition commands only consider books in that language.

| `preferred_language` | Marketplace |
|---|---|
| `fr`, `de`, `es`, `it` | audible.fr, audible.de, audible.es, audible.it |
| `ja` | audible.co.jp |
| `pt` | audible.com.br |
| `en-GB`, `en-AU`, `en-CA`, `en-IN` | audible.co.uk, audible.com.au, audible.ca, audible.in |
| `en` and any other | audible.com |

## Acquiring

The `acquire` section is only read by `complete`, `latest`, `queue`, `chapters` and `relay`. It is not shown in the settings
editor, which leaves it as it is, even on a reset.

| Key | Default | Meaning |
|---|---|---|
| `audiobookshelf_url` | empty | Base URL of your Audiobookshelf server, with its path if it has one. |
| `readmeabook_url` | empty | Base URL of your ReadMeABook server. |
| `prowlarr_url` | empty | Base URL of your Prowlarr server, for `latest` and `relay`. |
| `library_path` | empty | The library folder of Audiobookshelf as this machine sees it, for `chapters --rename-files` and `--repair`. An absolute path, a leading `~` is expanded. |
| `min_seeders` | `3` | Releases with fewer seeders are refused. Those announced with one or two often turn out to be dead. |
| `min_duration_minutes` | `45` | Shorter books are ignored. They are mostly excerpts and podcast episodes. |
| `max_series_volumes` | `40` | A series with more volumes than this in your language is ignored. They are usually magazines or publisher collections. |
| `search_pause` | `12s` | Pause between two tracker searches, 5 seconds at least. Trackers limit the request rate and may ban an account that searches faster. |
| `max_active` | `24` | `queue --send` stops sending when this many downloads are in progress in ReadMeABook. |
| `max_active_mp3` | `12` | The same limit for MP3 releases, which have to be merged after the download. |
| `feed_indexers` | `[]` | Prowlarr IDs of the indexers whose newest releases `latest` reads. |
| `feed_category` | `3030` | Newznab category read by `latest`. 3030 is "Audio/Audiobook". |
| `exclude` | `[]` | ASINs never to look for. |

A URL must start with `http://` or `https://` and must not contain a user name, a password, a query or a fragment.

## Secrets

Credentials are never read from the config file and never written to it, so the file can be shared or committed.

| Variable | Used by | Where to find it |
|---|---|---|
| `AUDIOSORT_ABS_TOKEN` | `complete`, `latest`, `queue --send`, `chapters` | An API key or user token of Audiobookshelf |
| `AUDIOSORT_RMAB_USER` | `complete`, `latest`, `queue --send` | A local ReadMeABook administrator account. Another account only sees its own requests, so books requested by others could be sent twice |
| `AUDIOSORT_RMAB_PASSWORD` | `complete`, `latest`, `queue --send` | Its password |
| `AUDIOSORT_PROWLARR_KEY` | `latest` | Prowlarr, Settings, General, API Key |

`relay` needs none of them: it forwards the API key that its client sends.

A command that lacks a setting stops before contacting anything and names all that is missing. With `--verbose` it
also prints the settings in use on stderr, where credentials are only said to be set or missing.

## Complete example

```yaml
sources:
  - audible
  - googlebooks
  - openlibrary
outputs:
  - opf
  - cover
default_output: ~/Audiobooks
copy_mode: false
parallel_workers: 4
skip_existing: true
preferred_language: en

acquire:
  audiobookshelf_url: https://books.example.com
  readmeabook_url: https://requests.example.com
  prowlarr_url: https://prowlarr.example.com
  library_path: /srv/audiobooks
  min_seeders: 3
  search_pause: 12s
  max_active: 24
  max_active_mp3: 12
  feed_indexers: [1]
  exclude:
    - B0EXAMPLE1
```

## Files AudioSort keeps

| Path | Content |
|---|---|
| `~/.config/audiosort/config.yaml` | Settings |
| `~/.cache/audiosort/metadata.db` | Metadata found by `scan` and `search`, kept 30 days. Safe to delete. |
| `~/.local/state/audiosort/` | What the acquisition commands remember: queue, search history, releases already seen or sent, original chapters and file names. Do not delete it if you may want to restore them. Do not share it either: a queued release keeps its search result, which can hold a download link with a personal key. Only its owner can read the files. |

The metadata cache can only be open in one AudioSort at a time. When it cannot be opened, the screens say so and
AudioSort carries on without it. `audiosort cache` shows its statistics, refreshes them (`r`) and clears it (`c`, then
confirm).
