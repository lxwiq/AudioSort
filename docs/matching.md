# How a release is matched to a book

A tracker returns names such as `Some.Title.T02.Author.2024.MP3.128kbps-GROUP`. Nothing in them is reliable: volume
numbers differ from one uploader to the next, bitrates are mislabelled, and the volumes of a series share most of their
words. Downloading the wrong book costs more than missing one, so AudioSort refuses whenever it has a doubt.

The rules live in `internal/release`, as pure functions with tests.

## Which books are looked for

`audiosort complete` starts from the books of your Audiobookshelf library that have an ASIN, because that is how it finds
their series in the Audible catalogue. A library without ASINs gives nothing with `--sources library`: match your books
in Audiobookshelf first.

A book is listed when all of this is true:

- it is in your `preferred_language` and not marked as abridged;
- it lasts at least `min_duration_minutes`;
- it is not in the library, neither by ASIN nor as another edition with the same title. Another volume of the series with
  that title does not count;
- it is not already requested in ReadMeABook, by ASIN or title, nor sent in the last 24 hours. A request that failed, or that
  waits for a release, is taken over;
- it is not in `exclude`, nor ignored in ReadMeABook.

A series is left alone when you already own or requested its complete edition ("intégrale"), when it has more than
`max_series_volumes` volumes in your language, or when it is too long to be read in full.

## Which names are accepted

Titles are compared in lowercase, without accents or punctuation. Text in brackets, volume numbers and generic words
(articles, "volume", "saga"...) do not count.

| Rule | Why |
|---|---|
| Every significant word of the book title must be there, up to the first six | Uploaders shorten long titles |
| The last name of an author, or a word of the series, must be there | Many books share a title, and authors a first name |
| No word that belongs to the title of another volume of the series, with one exception below | The surest sign of a neighbouring volume |
| For a book published in parts, the right part number and no other one. For a whole book, no part number | `9.1` and `9.2` have the same title |
| The number of the title, when it ends with one: "Title 2", or "Title, Tome 2" outside of a series | "Title 1" has the same words |
| No pack, range of volumes, trilogy, box set or complete edition | They are not the book that was asked for |
| No word that means abridged | A shortened version often passes the size rule |
| No file made for a children's story box | They hold extracts or retold versions |
| No mark of another language only, such as `[ENG]` or `French` | The same title often exists in several languages |

For the author or series rule, words that are also in the title do not count, unless the title has four significant words or
more. A long title is also accepted with the first name of the author.

Words of another volume are accepted when they stand in front of the book title and the release carries the volume number of
the book, with a label such as `T2` or `Tome 2`. Many series are known by the title of their first volume, which gives names
like `First.Title.T2.Second.Title`. Anywhere else, or without the right number, those words refuse the release.

A release that names several languages is accepted when that of the book is one of them. Short codes that are also common
words, such as `EN`, `DE`, `ES` or `IT`, only count in brackets, after the year, or just before the year, the bitrate or the
format. In lowercase they must stand alone there: "livre audio en MP3" says nothing about the language. A language written in
full, such as `French`, wins over them. Words of the book's own title, author or series are ignored: "Le Patient anglais" is
not taken for an English release.

A book whose title says nothing more than the name of its series is not searched at all. Only a volume number could tell
it from the others, and uploaders do not always number volumes the way the catalogue does. For the same reason, a volume
number that differs from the catalogue is not a problem when the title is enough to recognize the book. It refuses the
release in three cases:

- the book is not part of a series;
- another volume of the series has the same title;
- the catalogue lists no volume for the series.

Even then, a release without any volume number is accepted, and so is a release numbered 1 for a book that has no number in
the catalogue. When the title of the book has its own number, that one is compared, and it must be there.

## Which files are accepted

- **Size against length.** A release must weigh between 0.15 and 3 MiB per minute of the book. Less is an extract, more is
  a collection.
- **Bitrate against size.** When the name gives a bitrate, the one implied by the size and the length must agree with it
  within 15 %. Common mislabelling (half, three quarters, four thirds, one and a half, double) is tolerated. Any other
  ratio means different content, typically an abridged version.
- **Seeders.** At least `min_seeders`. `latest` accepts 2, because a new release has had little time to gather more, and so
  does the check made just before sending a book that already passed the stricter one.
- **One release, one book.** A release chosen for a book is not offered to another one, and neither is a release sent in the
  past year.

Among the releases left, M4B comes first (one file with its chapters, nothing to merge), then the number of seeders.

## From the queue to the download

`queue --send` first drops the books that have arrived or been requested since they were queued. A choice older than an
hour is searched again, and so is every book queued by `latest`. The best release of the moment is taken, with the same
rules. If none is safe any more, the book leaves the queue and can be searched again after two weeks.

A request is never repeated blindly. When ReadMeABook does not confirm one, the book is marked as unconfirmed and stays in
the queue. The next run, ten minutes later at the earliest, checks whether the request exists before trying again. After 3
failed attempts the book leaves the queue, and can be searched again after two weeks. A run that gives up without sending
anything does not count: the server is probably down.

## Pace

- At least `search_pause` (12 seconds) between two tracker searches, and 20 seconds between two sends. One search by series
  name serves all its volumes.
- A book searched without success is left alone for 14 days. A release examined by `latest --queue` is remembered for 90
  days, unless it was short of seeders: it may only be young, so the next run looks at it again.
- Catalogue answers are kept 30 days for a book and 7 days for a series.
- A run stops by itself after 3 searches or 3 sends in a row that failed, or 10 catalogue errors.

## Known limits

- A release without any language mark is accepted, whatever it holds. Most are in the language of the tracker, so this
  matters on international ones: check the list before you send it.
- Packs, volumes and collections are recognized in French, English and German, and by their main words in Spanish, Italian,
  Portuguese and Dutch. In another language, a collection may only be stopped by the size rule.
- Some correct releases are refused, for example when the uploader left the author and the series out. Nothing overrides
  the rules: request those by hand in ReadMeABook.
