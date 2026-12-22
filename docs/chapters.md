# Chapter titles

Audiobooks often reach Audiobookshelf with chapters called `27_CH_26_SOME_BOOK_128kbps` or `Some Book (27)`.
`audiosort chapters` gives them readable titles. It works through the Audiobookshelf API, and only shows what it would do
until you add `--apply`.

```bash
audiosort chapters                          # the whole library, nothing is changed
audiosort chapters ITEM_ID                  # one book, the last part of its address in Audiobookshelf
audiosort chapters --apply                  # write the titles
audiosort chapters --rename-files --repair  # show what the two extra jobs would do
audiosort chapters --restore ITEM_ID        # put back what was there before, or "all"
```

## Titles

A title that somebody typed cannot be guessed again, so when in doubt AudioSort leaves it as it is.

- **Titles that say something are kept**, whether they come from the files or from Audiobookshelf. They are only cleaned:
  track numbers that count up, release tags, bitrates and the words repeated from the book title, the subtitle or the
  series are removed.
- **Official chapters** replace titles that say nothing, such as `Track 3` or the name of the file, and plain numbers when
  they say more. They are used when the book has an ASIN and Audible publishes chapters for the same recording: the lengths
  must agree within a minute (0.2 % for long books), with or without the Audible jingles.
- **Numbers are kept.** When the present titles and the official ones are both plain numbers and disagree, nothing changes.
  Only a title without any number gets that of its position, and never one that another part already has.
- **One chapter per file** for a book made of several files without chapters of their own, when it has no chapters, when
  they do not cover the whole book, or when the names of the files say more. Chapters that cut the book at other places than
  its files were chosen by somebody and are kept.

Running it again on its own result changes nothing.

Numbers are written in the language that Audiobookshelf gives for the book: `Chapter 3`, `Chapitre 3`, `Kapitel 3`. A book
without a language gets that of `preferred_language`, and so does a book whose titles are already written in it. The
language of the edition on Audible does not matter: its labels are translated. French, English, German, Spanish, Italian,
Portuguese and Dutch are supported, and any other language gets the English words.

Official chapters are looked up at one book per second, so the first run on a large library takes a while. With `--apply`,
the books already in order are remembered and only looked up again after 30 days, which makes the next runs quick.

## Extra jobs

Both need `acquire.library_path`, the library folder as this machine sees it. AudioSort refuses to run them when the folder
is missing or empty, because an unmounted disk looks like a deleted library.

### Renaming files

`--rename-files` renames the files of the books made of several files after their chapters, numbered in playing order, such
as `03 - Low Tide.mp3`. Their content never changes, so torrents that share the data through hard links are not altered. A
torrent client that seeds the very same files, rather than links to them, no longer finds them under their old name.

A book is renamed as a whole or not at all, and no other file is replaced. A renaming that was interrupted is undone by the
next run with `--apply`; if some of its files cannot be seen at that time, it waits until they are back. A book is left for
later when its folder changed in the last ten minutes, or when its files are not the ones that Audiobookshelf lists.

Two kinds of books keep their file names:

- a copy much shorter than the official recording, because files may be missing, and copying the book again would then put
  the renamed ones there twice;
- a book at the same relative path as one of another library folder, because its files cannot be told apart from those of
  the other. `--rename-files` skips it, and its titles need a run without that option.

### Repairing

`--repair` fixes what Audiobookshelf can get wrong when it scans a book that is still being copied:

- an entry whose files are gone, while another entry has the same folder and all its files, is removed from the database.
  Both are checked again just before;
- a book whose files are not the ones on the disk is scanned again, at most once an hour;
- a file listed twice is kept once.

No audio file is touched.

## Going back

The chapters and file names in place before a change are kept in `~/.local/state/audiosort/`. `--restore` puts the oldest
ones back, for one book or for `all`. It writes at once, without `--apply`, and needs `acquire.library_path` if files were
renamed. Later runs leave a restored book alone, unless you give its ITEM_ID. Repairs are not undone.

What can be restored is restored, and the rest is reported: a file that is gone or whose old name is taken keeps its
present name, and chapters that do not fit the present length of the book are not sent. Run it again once that is solved.
