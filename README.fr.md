<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-wordmark-dark.svg">
    <img src="assets/logo-wordmark-light.svg" alt="AudioSort" width="440">
  </picture>
</p>

<p align="center">
  Rangez les livres audio que vous avez et trouvez ceux qui manquent à votre bibliothèque, depuis le terminal.
</p>

<p align="center"><a href="README.md">English</a> | Français</p>

<p align="center">
  <a href="https://github.com/lxwiq/AudioSort/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/lxwiq/AudioSort/release.yml?branch=main&amp;label=tests%20and%20build" alt="État des tests et de la compilation sur main"></a>
  <a href="https://github.com/lxwiq/AudioSort/releases/latest"><img src="https://img.shields.io/github/v/release/lxwiq/AudioSort" alt="Dernière version"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/lxwiq/AudioSort" alt="Version de Go"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-MIT-green" alt="Licence MIT"></a>
</p>

AudioSort est un seul binaire Go, en deux moitiés. La première fonctionne sans rien d'autre.

**Ranger les fichiers que vous avez.** Indiquez-lui un dossier en désordre. Il repère les livres, lit leurs tags, cherche
les métadonnées sur Audible, BookInfo, Google Books et Open Library, puis déplace ou copie chaque livre dans une
arborescence `Auteur/Titre` propre, avec une couverture et un fichier `metadata.opf`.

**Trouver ce qui manque.** Il compare votre bibliothèque Audiobookshelf au catalogue Audible et liste les volumes absents
des séries que vous possédez. Il peut ensuite chercher une release qui est vraiment le bon livre, la confier à votre
outil de téléchargement à un rythme mesuré, et donner à vos livres des titres de chapitres lisibles.

| Commande | Ce qu'elle fait | Nécessite |
|---|---|---|
| [`audiosort`](#menu) | Menu interactif | |
| [`scan`](#scan) | Ranger un dossier | |
| [`search`](#search) | Chercher les métadonnées d'un livre | |
| [`complete`](#complete) | Lister les volumes et les livres manquants, les chercher | Audiobookshelf, ReadMeABook |
| [`latest`](#latest) | Repérer dans les nouveautés les livres que vous n'avez pas | Audiobookshelf, ReadMeABook, Prowlarr |
| [`queue`](#queue) | Afficher, envoyer ou modifier la file des livres à télécharger | Audiobookshelf, ReadMeABook |
| [`chapters`](#chapters) | Nettoyer les titres de chapitres de votre bibliothèque | Audiobookshelf |
| [`relay`](#relay) | Donner de meilleurs résultats de recherche à ReadMeABook | Prowlarr, ReadMeABook |

> [!IMPORTANT]
> AudioSort ne fournit ni tracker, ni compte, ni contenu. Les cinq dernières commandes pilotent des serveurs que vous
> hébergez vous-même : [Audiobookshelf](https://www.audiobookshelf.org/),
> [ReadMeABook](https://github.com/kikootwo/ReadMeABook) et [Prowlarr](https://prowlarr.com/). Il vous appartient de ne
> télécharger que ce que vous avez le droit de télécharger.

La documentation détaillée du dossier `docs/` et les messages du programme sont en anglais.

## Installation

Prenez le binaire de votre système dans la [dernière version](https://github.com/lxwiq/AudioSort/releases/latest). Il y en
a un pour Linux et macOS (`amd64`, `arm64`) et pour Windows (`amd64`), avec un fichier `checksums.txt`.

```bash
curl -fLO https://github.com/lxwiq/AudioSort/releases/latest/download/audiosort-linux-amd64
chmod +x audiosort-linux-amd64
sudo mv audiosort-linux-amd64 /usr/local/bin/audiosort
audiosort --version
```

À partir de la version 2.0, chaque binaire est accompagné d'une attestation signée du commit et du workflow qui l'ont
produit, que la [CLI de GitHub](https://cli.github.com/) sait vérifier :

```bash
gh attestation verify /usr/local/bin/audiosort --repo lxwiq/AudioSort
```

Ou compilez-le vous-même, avec Go 1.27.5 ou plus récent :

```bash
git clone https://github.com/lxwiq/AudioSort.git
cd AudioSort
go build -o audiosort ./cmd/audiosort
```

Les exemples qui suivent supposent que `audiosort` est dans votre `PATH`.

## Premiers pas

1. **Choisissez votre langue.** Elle détermine la boutique Audible utilisée, et c'est le français par défaut. Pour en
   changer, lancez `audiosort config`, modifiez `preferred_language` (`en`, `de`, `en-GB`...) et enregistrez avec `s`.

2. **Analysez un dossier**, en copiant plutôt qu'en déplaçant le temps de découvrir l'outil :

   ```bash
   audiosort scan ~/Downloads/audiobooks --output ~/Audiobooks --copy
   ```

3. **Essayez à blanc.** Dans la liste des livres, appuyez sur `d` pour activer la simulation, puis sur `Entrée`. Le résumé
   indique combien de livres ont été reconnus et ce qui a échoué. Aucun fichier n'est touché.

   <p align="center"><img src="assets/scan.svg" alt="Écran d'analyse : cinq livres détectés, tous sélectionnés, simulation activée" width="760"></p>

4. **Lancez pour de vrai.** Relancez la même commande et appuyez sur `Entrée`.

Pour aller plus loin et trouver les livres qui manquent à une bibliothèque Audiobookshelf, remplissez les
[réglages d'acquisition](#réglages-des-commandes-dacquisition), puis lancez `audiosort complete`. La commande affiche une
liste et ne modifie rien.

## Commandes

`audiosort <command> --help` décrit toutes les options. Une commande qui échoue ou s'arrête avant la fin affiche
`Error: ...` sur la sortie d'erreur et se termine avec le code 1. Un livre isolé qui n'a pas pu être examiné est seulement
signalé dans les résultats, sauf par `chapters`, qui se termine avec le code 1 quand une de ses modifications a échoué.

### Menu

`audiosort` seul ouvre un menu : Scan (`s`), Search (`f`), Config (`c`) et Cache (`x`). Déplacez-vous avec les flèches ou
`j`/`k`, ouvrez avec `Entrée`, quittez avec `q`. `Ctrl+C` quitte depuis n'importe quel écran.

`audiosort config` et `audiosort cache` ouvrent directement ces deux écrans : l'éditeur de réglages, et les statistiques du
cache de métadonnées avec de quoi le vider.

### scan

```bash
audiosort scan ~/Downloads/audiobooks                         # vers default_output
audiosort scan ~/Downloads/audiobooks -o ~/Audiobooks --copy  # les options priment sur la configuration
audiosort -v scan ~/Downloads/audiobooks                      # affiche d'abord les réglages retenus
```

| Option | Rôle |
|---|---|
| `-o`, `--output` | Dossier de destination |
| `--copy` | Copier au lieu de déplacer. `--copy=false` force le déplacement |
| `--workers` | Nombre de livres traités en même temps, de 1 à 32 |

Tous les livres trouvés sont sélectionnés au départ.

| Touche | Action |
|---|---|
| `Espace` | Sélectionner ou désélectionner un livre |
| `a` | Sélectionner ou désélectionner tous les livres |
| `s` | Marquer les livres sélectionnés comme ignorés |
| `d` | Activer ou désactiver la simulation |
| `Entrée` | Traiter les livres sélectionnés |
| `?` | Aide |
| `q`, `Échap` | Retour |

### search

```bash
audiosort search the lighthouse keeper
```

Les résultats viennent de toutes les sources activées. `Entrée` affiche le détail d'un livre, `Tab` lance une nouvelle
recherche. Les guillemets sont facultatifs.

### complete

```bash
audiosort complete                      # liste les livres manquants, ne modifie rien
audiosort complete --sources library    # seulement les séries que vous avez déjà
audiosort complete --search --max 30    # en cherche 30, met en file les correspondances sûres
```

| Option | Défaut | Rôle |
|---|---|---|
| `--sources` | les quatre | Où chercher : `library` (les autres volumes de vos séries), `popular`, `new`, `categories` (celles choisies dans ReadMeABook) |
| `--search` | non | Chercher sur les trackers et mettre en file les correspondances sûres |
| `--max` | `120` | Nombre de livres cherchés par exécution |
| `--pages` | `3` | Nombre de pages du catalogue lues par rayon |

Voici ce que le programme affiche pour une petite bibliothèque de démonstration aux livres inventés :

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

Les trackers de démonstration proposaient pourtant quelque chose pour les deux derniers : un MP3 trop petit pour onze
heures d'écoute au débit annoncé, et une release avec un seul seeder. Les deux ont été refusés.

Les autres volumes d'une série ne sont trouvés qu'à partir des livres de la bibliothèque qui ont un ASIN : commencez par
identifier vos livres dans Audiobookshelf. Un livre manquant qui appartient à une série amène toute la série. Une recherche
prend volontairement du temps : AudioSort attend 12 secondes entre deux requêtes pour ménager les trackers. Les livres
cherchés sans succès sont laissés de côté pendant deux semaines.

### latest

```bash
audiosort latest           # liste les nouveautés que vous n'avez pas
audiosort latest --queue   # les met en file et retient les releases déjà vues
audiosort latest --all     # réexamine les releases déjà vues
```

La commande lit, à travers Prowlarr, les dernières releases des indexeurs de `feed_indexers` et retrouve la fiche de chacune
dans le catalogue. Une release qui manque encore de seeders n'est pas retenue : le prochain `latest --queue` la regardera
de nouveau.

### queue

```bash
audiosort queue                       # ce qui attend
audiosort queue --send                # envoie ce qui peut l'être maintenant, puis se termine
audiosort queue --remove B0EXAMPLE1   # retire un livre
```

`--send` confie des livres à ReadMeABook jusqu'à ce que `max_active` téléchargements soient en cours, ou `max_active_mp3`
pour les releases MP3. La commande n'attend jamais : le reste demeure en file pour la prochaine fois, ce qui convient bien
à cron. Un livre que ReadMeABook ne confirme pas y reste aussi, et quitte la file après 3 tentatives en échec.

Afficher la file ne demande aucune configuration, et fonctionne pendant qu'une longue recherche la remplit.

### chapters

```bash
audiosort chapters                          # montre les changements pour toute la bibliothèque
audiosort chapters ITEM_ID                  # pour un livre, la fin de son adresse dans Audiobookshelf
audiosort chapters --apply                  # les écrit dans Audiobookshelf
audiosort chapters --restore all            # remet ce qu'il y avait avant
```

Les titres sont débarrassés des numéros de piste, des mentions de release et des répétitions du titre du livre. Quand
Audible publie les chapitres du même enregistrement, ce sont eux qui sont utilisés. Un titre réduit à un numéro suit la langue du
livre : `Chapitre 3`, `Chapter 3`, `Kapitel 3`. Le contenu des fichiers audio ne change jamais.

| Option | Rôle |
|---|---|
| `--apply` | Faire les changements. Sans elle, chaque tâche ne fait que les montrer |
| `--rename-files` | Renommer aussi les fichiers des livres en plusieurs fichiers, d'après leurs chapitres |
| `--repair` | Retirer aussi les entrées fantômes, relancer l'analyse des livres incomplets et enlever les pistes en double |
| `--restore` | Remettre les chapitres et les noms de fichiers précédents d'un livre, ou de tous avec `all` |

`--rename-files` et `--repair` ont besoin de `acquire.library_path`, le dossier de la bibliothèque tel que cette machine le
voit. Les détails sont dans [docs/chapters.md](docs/chapters.md).

### relay

```bash
audiosort relay                              # écoute sur 127.0.0.1:9697
audiosort relay --listen 127.0.0.1:9800 --min-seeders 1
```

Un petit serveur HTTP entre ReadMeABook et Prowlarr. À chaque recherche, il en ajoute une sans le numéro de volume, regarde
aussi dans la catégorie des livres pour y trouver les livres audio mal classés, et écarte les torrents morts et les packs.
Donnez à ReadMeABook l'adresse du relais à la place de celle de Prowlarr et gardez la même clé d'API.

Le relais n'ajoute aucune authentification et parle en HTTP simple : gardez-le sur `127.0.0.1` ou sur un réseau privé. La mise
en place et un service systemd sont dans [docs/relay.md](docs/relay.md).

## Configuration

Les réglages sont dans `~/.config/audiosort/config.yaml`, ou dans le fichier donné avec `--config`. Vous pouvez les modifier
avec `audiosort config`. Toutes les clés sont facultatives. Une faute de frappe ou une valeur invalide arrête le programme
en indiquant le fichier, la ligne et le problème : elle n'est jamais remplacée en silence par une valeur par défaut.

| Clé | Défaut | Rôle |
|---|---|---|
| `preferred_language` | `fr` | Langue des métadonnées, boutique Audible et langue des livres à chercher |
| `default_output` | `~/Audiobooks-organized` | Dossier de destination |
| `copy_mode` | `false` | Copier les fichiers au lieu de les déplacer |
| `skip_existing` | `true` | Passer un livre dont le dossier existe déjà, garder les fichiers annexes déjà présents |
| `outputs` | `[opf, cover]` | Fichiers écrits à côté de chaque livre : `opf`, `cover`, `json` |
| `sources` | les quatre | `audible`, `bookinfo`, `googlebooks`, `openlibrary`, par ordre de préférence |
| `parallel_workers` | `4` | De 1 à 32 |

### Réglages des commandes d'acquisition

```yaml
preferred_language: fr

acquire:
  audiobookshelf_url: https://books.example.com
  readmeabook_url: https://requests.example.com
  prowlarr_url: https://prowlarr.example.com   # pour "latest" et "relay"
  feed_indexers: [1]                           # identifiants d'indexeurs Prowlarr, pour "latest"
  library_path: /srv/audiobooks                # pour "chapters --rename-files" et "--repair"
```

Les secrets ne sont lus que dans l'environnement, jamais dans le fichier de configuration :

| Variable | Nécessaire à |
|---|---|
| `AUDIOSORT_ABS_TOKEN` | `complete`, `latest`, `queue --send`, `chapters` |
| `AUDIOSORT_RMAB_USER`, `AUDIOSORT_RMAB_PASSWORD` | `complete`, `latest`, `queue --send` |
| `AUDIOSORT_PROWLARR_KEY` | `latest` |

`relay` n'a besoin d'aucune : il transmet la clé que son client envoie.

Une commande à qui il manque un réglage le nomme et s'arrête avant de contacter quoi que ce soit. Les autres clés de
`acquire` (nombre minimal de seeders, taille maximale d'une série, rythme, capacité, livres exclus) ont des valeurs par
défaut raisonnables. Elles sont toutes décrites dans la [référence de configuration](docs/configuration.md).

## Lancer à heures fixes

Cron ne lit pas le profil de votre shell. Gardez donc les secrets dans un fichier que vous seul pouvez lire, par exemple
`~/.config/audiosort/env`, après un `chmod 600` :

```sh
export AUDIOSORT_ABS_TOKEN='...'
export AUDIOSORT_RMAB_USER='...'
export AUDIOSORT_RMAB_PASSWORD='...'
export AUDIOSORT_PROWLARR_KEY='...'
```

Puis, avec le chemin complet du binaire :

```cron
# m   h    dom mon dow  command
*/15  *    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort queue --send     >> "$HOME/audiosort.log" 2>&1
5     */6  *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort latest --queue   >> "$HOME/audiosort.log" 2>&1
20    3    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort complete --search >> "$HOME/audiosort.log" 2>&1
50    5    *   *   *    . "$HOME/.config/audiosort/env" && /usr/local/bin/audiosort chapters --apply >> "$HOME/audiosort.log" 2>&1
```

Les exécutions de `complete`, `latest`, `queue --send` et `queue --remove` ne se chevauchent jamais : la seconde signale
qu'une autre est en cours et s'arrête, si bien qu'une longue recherche retarde le prochain envoi. La file est enregistrée
après chaque étape : une exécution interrompue ne perd rien.

## Comment une release est jugée sûre

Télécharger le mauvais livre est pire que n'en trouver aucun : au moindre doute, AudioSort refuse. Une release n'est gardée
que si tout ceci est vrai :

- son nom contient les mots importants du titre du livre, et au moins un mot de l'auteur ou de la série ;
- rien dans son nom ne désigne un autre volume de la série, et elle porte le bon numéro de partie quand un livre est
  découpé en parties ;
- ce n'est ni un pack, ni une intégrale, ni une suite de volumes ;
- elle n'est pas marquée comme étant seulement dans une autre langue ;
- sa taille correspond à la durée du livre, et au débit indiqué dans son nom s'il y en a un ;
- elle a au moins `min_seeders` seeders ;
- elle n'a pas déjà été choisie pour un autre livre.

Parmi celles qui restent, un M4B l'emporte sur un MP3, puis c'est le nombre de seeders qui compte. Un livre dont le titre
n'est que le nom de sa série n'est jamais cherché, car rien ne distinguerait ses volumes. Les livres dans une autre langue,
les versions abrégées et les livres très courts sont écartés dès le départ.

Certaines releases seront manquées : c'est le compromis voulu. Les règles connaissent les mots habituels des releases
françaises, anglaises et allemandes, et les principaux en espagnol, italien, portugais et néerlandais. Une release qui ne dit
rien de sa langue est acceptée : si vos trackers sont internationaux, regardez la file avant de l'envoyer. Les règles
complètes, leurs raisons et leurs limites connues sont dans [docs/matching.md](docs/matching.md).

## Ce qui est sans risque par défaut

| Commande | Sans option | Ce qui modifie quelque chose |
|---|---|---|
| `scan` | **Déplace les fichiers** une fois `Entrée` pressée | `d` pour simuler, `--copy` pour garder les originaux |
| `search` | Ne fait que lire | |
| `complete` | Liste | `--search` interroge les trackers et remplit la file locale |
| `latest` | Liste | `--queue` remplit la file locale |
| `queue` | Liste | `--send` lance des téléchargements, `--remove` modifie la file |
| `chapters` | Montre les changements | `--apply` écrit dans Audiobookshelf, et renomme des fichiers avec `--rename-files`. `--restore` revient en arrière |
| `relay` | Répond aux recherches | Il ne fait que transmettre ce que ses clients demandent |

`scan` n'écrase jamais un fichier audio. Un déplacement d'un disque à l'autre est une copie vérifiée, et l'original n'est
supprimé qu'une fois le livre entier en place. Quand un fichier d'un livre échoue, les autres sont remis à leur place.

`chapters` conserve les chapitres et les noms de fichiers précédents avant d'écrire quoi que ce soit, pour que `--restore`
puisse les remettre. Les réparations de `--repair` ne sont pas annulées. Elles ne touchent que la base d'Audiobookshelf,
jamais vos fichiers.

## Fichiers produits

```
Audiobooks/
└── Nom de l'auteur/
    └── Titre du livre/
        ├── audiofile.mp3
        ├── metadata.opf
        └── cover.jpg
```

Si la destination contient déjà une bibliothèque, son organisation est détectée et reprise (`Auteur/Titre`,
`Auteur/Série/Titre` ou `Titre`). Formats audio : `mp3`, `m4a`, `m4b`, `flac`, `ogg`, `wma`. Le contenu des fichiers annexes et
les règles de nommage sont dans [docs/output-files.md](docs/output-files.md).

AudioSort garde un cache de métadonnées dans `~/.cache/audiosort/` pendant 30 jours, et la file, l'historique des recherches
et les chapitres d'origine dans `~/.local/state/audiosort/`. Vous seul pouvez lire ce second dossier. Ne le partagez pas : une
release en file peut contenir un lien de téléchargement avec une clé personnelle.

## Passer de la 1.x à la 2.0

- **Nouveau :** les commandes `complete`, `latest`, `queue`, `chapters` et `relay`, et la section `acquire` du fichier de
  configuration. `scan`, `search`, `config` et `cache` fonctionnent comme avant, et rien ne contacte vos serveurs tant que
  cette section n'est pas remplie.
- **Configuration :** un fichier enregistré par la 1.x se charge toujours, avec un avertissement sur `output_format` (voir plus
  bas). Un fichier modifié à la main peut être refusé : les clés inconnues et les valeurs invalides, autrefois ignorées, sont
  maintenant des erreurs qui nomment la ligne ou le réglage.
- **Supprimé :** la clé `output_format` et `scan --format`. Elles n'ont jamais eu d'effet : l'organisation des dossiers est
  [détectée](docs/output-files.md#folder-layout), et la clé `outputs` choisit les fichiers annexes. Retirez la clé de votre
  fichier de configuration pour faire taire l'avertissement. Un script qui utilise `--format` doit s'en passer.
- **`scan` :** `--config` et la clé `parallel_workers`, autrefois ignorées, sont maintenant suivies. Un fichier audio existant
  n'est jamais écrasé.
- **Compiler depuis les sources** demande Go 1.27.5 au lieu de 1.26.3. Les binaires publiés ne demandent rien.

## Dépannage

**`invalid config file ...`** Le message donne le fichier, la ligne et le problème. Corrigez-le, ou utilisez un autre
fichier avec `--config`.

**`... needs settings that are missing`** Le message liste les clés de configuration et les variables d'environnement à
remplir. Relancez avec `-v` pour voir lesquelles ont été trouvées.

**Aucun livre trouvé.** Chaque dossier qui contient directement des fichiers audio est un livre, et les fichiers placés
directement dans le dossier analysé forment un seul livre. Vérifiez le chemin et les formats ci-dessus.

**Un livre est passé.** Son dossier de destination existe déjà. Mettez `skip_existing: false` pour le traiter quand même.

**Pas de métadonnées, ou le mauvais livre.** AudioSort cherche avec les tags d'album et d'artiste, ou avec le nom du
dossier. Corrigez-les, ou regardez avec `audiosort search` ce que les sources savent de ce titre. Vérifiez aussi
`preferred_language`.

**Le cache ne s'ouvre pas.** Un autre AudioSort est sans doute en cours. Le programme s'en passe en attendant.

**`complete --search` ne trouve rien pour un livre que vous voyez sur un tracker.** Lisez
[pourquoi une release est refusée](docs/matching.md). Le même livre est cherché de nouveau après deux semaines.

## Développement

```bash
go build ./...
go test -race ./...
go vet ./...
golangci-lint run
```

| Chemin | Rôle |
|---|---|
| `cmd/audiosort`, `internal/cli` | Point d'entrée et commandes |
| `internal/tui` | Écrans du terminal, avec [Bubble Tea](https://github.com/charmbracelet/bubbletea) |
| `internal/core`, `internal/metadata`, `internal/output`, `internal/cache` | Rangement : analyse, métadonnées, fichiers annexes, cache |
| `internal/release` | Règles de correspondance, fonctions pures |
| `internal/acquire`, `internal/chapters`, `internal/relay` | Livres manquants et file, titres de chapitres, relais de recherche |
| `internal/abs`, `internal/readmeabook`, `internal/prowlarr` | Clients des trois serveurs |

Les issues et les pull requests sont les bienvenues. Les tests n'utilisent jamais le réseau : les serveurs sont remplacés par
`httptest`.

Un push sur `main` publie une version une fois passés les tests, le linter et la recherche de vulnérabilités. Le numéro suit les
messages de commit : `feat:` augmente le numéro mineur, `feat!:` ou une ligne `BREAKING CHANGE:` le majeur, tout le reste
le correctif.

## Licence

[MIT](LICENSE).

Construit avec [Bubble Tea, Bubbles et Lip Gloss](https://charm.sh), [Cobra](https://github.com/spf13/cobra),
[bbolt](https://github.com/etcd-io/bbolt) et [tag](https://github.com/dhowden/tag).
