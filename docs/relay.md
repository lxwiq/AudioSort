# Search relay

ReadMeABook searches trackers with the Audible title as it is, for example `The Salt Road - Volume 03`, in the audiobook
category. Uploaders seldom write it that way, and some trackers file part of their audiobooks under books. A search then
comes back empty although the release exists, or puts a dead torrent forward.

`audiosort relay` is a small HTTP server that sits between ReadMeABook and Prowlarr and improves these searches.

## What it does to a search

1. It sends the original search.
2. It adds a search without the noise of the Audible title (text in brackets, translator credits, taglines) and one
   without the volume number. ReadMeABook recognizes the right volume in the results by itself.
3. When the search is for audiobooks (3030), it also covers the books category (7000), and only keeps the audio releases
   from it, presented as audiobooks.
4. It leaves out the torrents with fewer than `--min-seeders` seeders, and the packs unless the search asked for one.

Volume and pack words are recognized in French, English, German, Spanish, Italian, Portuguese and Dutch (`Tome 2`,
`Band 2`, `Box Set`...).

ReadMeABook ranks the results by itself, so a doubtful release is shown rather than hidden. In `Tome 3 - 64kbps`,
`Tome 1 - 12 ...` and `Tome 1/2` the second number is not the end of a range, and a `version intégrale` is one
unabridged book. `La série complète` may be a single audio drama: it only counts as a pack when the search has a
volume number and the release has none.

The results are merged without duplicates. A variant is only sent when it really differs from the original, to spare the
trackers.

An answer of more than 16 MiB or 10,000 releases, or one that is not a list of releases, is not improved: the search
goes to Prowlarr as it came, and its answer is passed on. The log says so.

Every other request (downloads, connection tests, RSS feeds...) goes to Prowlarr unchanged.

## Setting it up

1. Set `acquire.prowlarr_url` in the [config file](configuration.md#acquiring). Nothing is needed in the environment.

2. Start the relay:

   ```bash
   audiosort relay
   ```

3. In the settings of ReadMeABook, replace the address of Prowlarr by the one of the relay, `http://127.0.0.1:9697` by
   default. Keep the same API key.

| Flag | Default | Meaning |
|---|---|---|
| `--listen` | `127.0.0.1:9697` | Address to listen on, as `HOST:PORT` |
| `--min-seeders` | `2` | Leave out the torrents with fewer seeders, `0` keeps them all |

The relay does not rewrite the download links in the results. If searches work but downloads fail, check that ReadMeABook
can reach the address in these links.

`GET /health` answers `ok` while the relay runs. The relay writes one line per search on stderr, with what it found and
what it left out, never the API key: it is replaced by `[redacted]` wherever an error quotes it, in the log and in the
error messages sent to the client. What Prowlarr answers is otherwise passed on as it is, and its download links do hold
the key.

## Security

The relay adds no authentication. It forwards the API key that the client sends, and Prowlarr checks it. The traffic is
plain HTTP.

It listens on `127.0.0.1` by default, so only programs of the same machine can reach it. When ReadMeABook runs in a
container or on another machine, give `--listen` an address that it can reach, on a private network. Never expose the
relay to the internet.

## Running it as a service

With systemd, as a service of your own user, in `~/.config/systemd/user/audiosort-relay.service`:

```ini
[Unit]
Description=AudioSort search relay

[Service]
ExecStart=/usr/local/bin/audiosort relay
Restart=on-failure
NoNewPrivileges=yes

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now audiosort-relay
loginctl enable-linger "$USER"            # keep it running when you are logged out
journalctl --user -u audiosort-relay -f   # follow the searches
```
