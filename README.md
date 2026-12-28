<img align="right" width="88" src="https://raw.githubusercontent.com/TheIntroDB/theintrodb-assets/main/badge.png" alt="TheIntroDB">

[![Go 1.27.5%2B](https://img.shields.io/badge/Go-1.27.5%2B-00ADD8?style=flat-square&logo=go&logoColor=4ade80&labelColor=0d0d0d)](https://go.dev)
[![License](https://img.shields.io/github/license/TheIntroDB/go-episode-remapper?style=flat-square&logo=gnu&logoColor=4ade80&label=License&labelColor=0d0d0d&color=038939)](https://github.com/TheIntroDB/go-episode-remapper/blob/main/LICENSE)

[![Stars](https://img.shields.io/github/stars/TheIntroDB/go-episode-remapper?style=flat-square&logo=github&logoColor=4ade80&label=Stars&labelColor=0d0d0d&color=038939)](https://github.com/TheIntroDB/go-episode-remapper/stargazers)
[![Issues](https://img.shields.io/github/issues/TheIntroDB/go-episode-remapper?style=flat-square&logo=github&logoColor=4ade80&label=Issues&labelColor=0d0d0d&color=038939)](https://github.com/TheIntroDB/go-episode-remapper/issues)
[![Last commit](https://img.shields.io/github/last-commit/TheIntroDB/go-episode-remapper?style=flat-square&logo=git&logoColor=4ade80&label=Last%20commit&labelColor=0d0d0d&color=038939)](https://github.com/TheIntroDB/go-episode-remapper/commits)
[![Discord](https://img.shields.io/discord/1457550295742812307?style=flat-square&logo=discord&logoColor=4ade80&label=Discord&labelColor=0d0d0d&color=038939)](https://discord.com/channels/1457550295742812307/1457550298255200380)

### TheIntroDB – Go Episode Remapper

---

A go module to help remap between TVDB, TMDB, and IMDb episode order

## CLI
- Automatically loads `./.env` if present (without overriding already-exported env vars).
- Env vars:
  - TVDB_API_KEY
  - TVDB_PIN (optional)
  - TMDB_BEARER_TOKEN (required for tmdb2tvdb and for tvdb2tmdb/imdb2tmdb when TVDB remote ids are missing)

TMDB → TVDB:

```bash
go run ./cmd/remap -direction tmdb2tvdb -tmdb-id 123 -season 1 -episode 18
```

TVDB → TMDB:

```bash
go run ./cmd/remap -direction tvdb2tmdb -tvdb-id 456 -season 1 -episode 18
```

TVDB → IMDb (derives the numbering IMDb uses for the episode — see
[`pkg/remap/tvdb2imdb.md`](pkg/remap/tvdb2imdb.md) for how the order is chosen):

```bash
go run ./cmd/remap -direction tvdb2imdb -tvdb-id 73871 -season 0 -episode 2
```

IMDb → TMDB (resolves the TVDB series from the IMDb id; IMDb and TVDB usually
share the same season/episode numbering, so the TVDB record's name + air date
find the episode on TMDB even when TMDB's season structure differs):

```bash
go run ./cmd/remap -direction imdb2tmdb -imdb-id tt0434665 -season 14 -episode 19
```

Batch mode — map every unique (imdb_id, season, episode) in a feed-sync
mismatches JSON (URL or local file), deduped, with one result row each:

```bash
go run ./cmd/remap -mismatches https://feed-sync.pumpkin.st/mismatches
go run ./cmd/remap -mismatches ./mismatches.json
```

Episode identity hints — these qualify the season/episode numbers, which are only
meaningful relative to a TVDB numbering order (`alternate`, `dvd`, …). See
[`pkg/remap/hints.md`](pkg/remap/hints.md) for the full contract and the live
verification table.

```bash
# a library that follows TVDB's alternate order, sending alternate numbers
go run ./cmd/remap -direction tvdb2tmdb -tvdb-id 73871 -season 7 -episode 1 \
  -tvdb-order alternate -episode-name Rebirth

# pin the episode by its TVDB id (unique across every order)
go run ./cmd/remap -direction tvdb2tmdb -tvdb-id 73871 -season 6 -episode 1 \
  -tvdb-episode-id 8234611

# IMDb-numbered caller that already knows the TMDB series id
go run ./cmd/remap -direction imdb2tmdb -imdb-id tt0149460 -tmdb-id 615 \
  -season 7 -episode 1 -tvdb-order alternate
```

Flags: `-tvdb-order`, `-tvdb-episode-id`, `-episode-name`. Accepted order
spellings include the Jellyfin `Series.DisplayOrder` aliases `altdvd` and
`alttwo`.

## Library
- Entry point: pkg/remap
  - NewMapper(remap.Options)
  - (*Mapper).TmdbToTvdb(ctx, tmdbSeriesID, season, episode)
  - (*Mapper).TvdbToTmdb(ctx, tvdbSeriesID, season, episode)
  - (*Mapper).TvdbToTmdbWithHints(ctx, tvdbSeriesID, season, episode, remap.EpisodeHints{…})
  - (*Mapper).TvdbToImdb(ctx, tvdbSeriesID, season, episode)
  - (*Mapper).TvdbToImdbWithHints(ctx, tvdbSeriesID, season, episode, remap.EpisodeHints{…})
  - (*Mapper).ImdbToTmdb(ctx, imdbID, season, episode)
  - (*Mapper).ImdbToTmdbWithTMDB(ctx, imdbID, tmdbSeriesID, season, episode)
  - (*Mapper).ImdbToTmdbWithHints(ctx, imdbID, tmdbSeriesID /* 0 = resolve from TVDB */, season, episode, remap.EpisodeHints{…})
- The no-hints entry points are thin wrappers over the hint-aware ones, so their
  behaviour is unchanged. An unset `FallbackSeasonTypes` now takes the module's
  documented default (`official, dvd, alternate, regional`) instead of silently
  searching the primary season type only.
- Anime ids: pkg/anime — AniList, AniDB and MyAnimeList → TVDB, from
  [animap](https://github.com/cplieger/animap)'s mapping. See
  [`pkg/anime/anime.md`](pkg/anime/anime.md) for the reading rule, the error
  taxonomy and its data licence.
  - anime.New(document) / anime.Build(fetched *mapread.Fetched)
  - (*Resolver).OnTVDBByAniList(anilistID, episode)
  - (*Resolver).OnTVDBByAniDB(anidbID, episode)
  - (*Resolver).OnTVDBByMAL(malID, episode)
  - (*Resolver).FilmsByAniList / FilmsByMAL / FilmsByAniDB → TMDB movie ids

## Go version

`go 1.27.5`, because animap's reader (`mapread`) requires it. Go's toolchain
switching downloads it automatically for consumers, but a build that pins its own
toolchain needs to move too.

## License

**MIT License** (`MIT`) — see [LICENSE](LICENSE) for the full text. Every source file carries `SPDX-License-Identifier: MIT`.

---

--

<p align="center">
  <a href="https://theintrodb.org"><img src="https://raw.githubusercontent.com/TheIntroDB/theintrodb-assets/main/badge.png" alt="TheIntroDB" width="44" height="44"></a>
  <br><br>
  <sub><b>TheIntroDB</b> · community-submitted intro, recap, credits and preview timestamps for your media server<br>
  <a href="https://theintrodb.org">theintrodb.org</a> · <a href="https://github.com/TheIntroDB">GitHub</a> · <a href="https://discord.com/channels/1457550295742812307/1457550298255200380">Discord</a></sub>
</p>
