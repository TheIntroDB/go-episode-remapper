# Anime ids: AniList, AniDB and MyAnimeList → TVDB

`pkg/anime` answers the question an anime-first client has but cannot answer
itself: *this is AniList 21 episode 1 — which TVDB episode is that?*

TVDB is the identity this module and TheIntroDB are built on, and a series'
`season`/`episode` only means something inside a numbering order, so the answer
is a placement on a TVDB series in **official (`default`) order** — the same
order `pkg/remap` converts through. That is deliberate: an answer from here can
be handed straight to a remap or to any TVDB-keyed lookup without a second
translation step.

The data comes from [animap](https://github.com/cplieger/animap), mirrored for
TheIntroDB at [TheIntroDB/animap](https://github.com/TheIntroDB/animap). Nothing
here calls an upstream API: the mapping is a file, and this package is its
reader.

## Two ways in, one way out

```go
import (
    "github.com/cplieger/animap/mapread"
    "github.com/Pasithea0/go-tmdb-episodes-fix/pkg/anime"
)

// once, at refresh time
resolver, err := anime.Build(fetched)        // fetched *mapread.Fetched

// per request
placements, err := resolver.OnTVDBByAniList(21, 1)  // entry episode 1
placements, err = resolver.OnTVDBByAniDB(23, 1)     // AniDB regular episode 1
placements, err = resolver.OnTVDBByMAL(1, 1)        // entry episode 1
```

AniList and MyAnimeList number **entry** episodes: flat, 1-based, in AniList's
order, continuing across parts. AniDB numbers its own anime's episodes, and this
package only addresses the **regular** ones — a special is reachable by its
entry.

`Placement` carries `Series`, `Season`, `Episode`, the TVDB `TVDBEpisodeID` when
the mapping holds it, and two flags:

- `Default` — the placement rests only on anime-lists' carry-over default rather
  than on a stated mapping. It is not a synonym for wrong, and it is not hidden
  here: a caller that needs stated placements filters on it. The 2026-12-21
  release has 5,894 such targets, and 2,050 of its 10,054 answerable entries rest
  on nothing else.
- `Combined` — one entry episode that is several AniDB episodes at once. Three
  entries in the current release are like this, and a whole anime can be one
  entry episode. Each of its placements carries the flag, so a caller can tell a
  coordinate with aliases from an episode that is an entire arc.

## Reading rule, and the errors that follow from it

A placement comes from the row's `regular` run covering the AniDB episode: the
target's `season`/`episode` is the run's **first** episode, the offset is applied
per episode, and a target's `episode_ids` are aligned with the run (one per
episode). A run without the `tvdb` member states nothing; an empty list states
that the episode is nowhere on TVDB.

Those are different answers, so they are different errors, because only one of
them can change:

| error | meaning | retry? |
| --- | --- | --- |
| `ErrUnknownID` | the id is not in the mapping | only on a new release |
| `ErrNoParts` | the entry states no AniDB episodes (~21% of entries) | only on a new release |
| `ErrUnstated` | nothing is stated for this episode | only on a new release |
| `ErrNoTVDB` | stated to be nowhere on TVDB, or the anime has no TVDB id | never |
| `ErrEpisodeOutside` | episode 0, past what the entry covers, or past the anime's last regular episode | caller bug |
| `ErrAmbiguousID` | a MAL id on several entries that disagree | never |
| `ErrNoFilm` | no TMDB movie is stated | only on a new release |

A number past the anime's last regular episode is `ErrEpisodeOutside` on every
path, however the row is shaped: a row carrying AniDB's episode list answers a
nowhere statement for it, and `ErrNoTVDB` would cache a mistyped number as a
permanent miss. A run the mapping names past that number is a real statement
about a real episode — AniDB lists episodes no run places — and is answered as
one.

A MAL id is not one-to-one with entries: 25 of them in the 2026-12-28 release sit
on more than one. When those entries place the episode identically it is answered
once; when they disagree it is `ErrAmbiguousID`, because picking one would serve
a neighbouring entry's episode silently. Identically means everything a caller
receives — the coordinate, the TVDB episode id and `Combined` — not only the
coordinate: two entries can agree on S1E1 and disagree on which TVDB episode that
is, and keeping the first entry's copy would make the answer depend on AniList id
order. An entry stating the episode is nowhere also disagrees with one that places
it, since both cannot be true. Silence is not disagreement: `ErrUnstated`,
`ErrNoParts` and `ErrEpisodeOutside` say the entry has nothing to say about this
episode, so they leave the stating entry's answer standing.

Two targets naming the same TVDB coordinate are one placement, and the stated
target wins outright — including its TVDB episode id, which is the one that was
not guessed. A default target's guessed id never fills a stated placement's
missing id, so the answer is the same whichever order the runs are written in.

## Films

Anime films are placed on **TMDB**, not TVDB, so `FilmsByAniList`,
`FilmsByMAL` and `FilmsByAniDB` return TMDB movie ids: an input to a TMDB → TVDB
film lookup, not a TVDB id. There is no episode to ask about.

The AniList and MAL questions are answered by the entries those ids reach, so an
entry holding parts of two anime answers with the films of both. The AniDB
question is answered by the anime's own row, so it returns that anime's films
alone — including films no entry links to, which the entry path cannot reach at
all.

## Refreshing

`anime.Build` is the build hook of `mapread.Refresher`, which owns the download,
the digest verification and the held copy:

```go
refresher := &mapread.Refresher[*anime.Resolver]{
    Source:  mapread.Source{Repo: "TheIntroDB/animap"},
    Client:  &http.Client{Timeout: 3 * time.Minute},
    Build:   anime.Build,
    BuildID: "your-app/1.2.3",
}
next, resolver, outcome, err := refresher.Refresh(ctx, held)
```

Point `Source.Repo` at `TheIntroDB/animap` to read the mirrored release; upstream
works identically. `Resolver` is safe for concurrent use, and its id indexes are
built on first use, so a refresh costs the document and nothing else.

## The document is not MIT

This package is MIT like the rest of the module. The mapping is not: it is
ODbL 1.0 with its contents under DbCL 1.0, and the ids it carries belong to
AniDB and friends under their own terms. Its `NOTICE` travels with the data —
keep it, and do not republish the placements as your own dataset.
