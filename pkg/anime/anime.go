// SPDX-License-Identifier: MIT
// Copyright (C) 2026 TheIntroDB

// Package anime resolves AniList, AniDB and MyAnimeList ids to TheTVDB
// coordinates through animap's mapping.
//
// animap is a separate dataset -- https://github.com/cplieger/animap, mirrored
// for TheIntroDB at https://github.com/TheIntroDB/animap -- that says which
// TVDB episode an AniDB episode is. This package is the reader: it answers the
// question an anime app actually has, "this is AniList 21 episode 1, which TVDB
// episode is that", without the caller carrying its own conversion table.
//
// It is not a metadata source. It knows ids and placements, never titles, air
// dates or episodes' contents, and it can only answer for what the mapping
// states: a series the mapping does not place is ErrNoTVDB or ErrUnstated, not
// a guess.
//
// Every placement is on a TVDB series in official (default) order, which is the
// order pkg/remap stores and converts through, so an answer from here feeds
// straight into a remap or a TVDB-keyed lookup.
package anime

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/cplieger/animap/mapread"
)

// Errors this package answers with. They are sentinels so a caller can tell a
// missing mapping (the document says nothing, or the id is not in it) from a
// mapping that is present and places the episode nowhere -- the two have
// different retry stories: the first changes with the next release of the
// mapping, the second does not.
var (
	// ErrUnknownID: the id is not in the mapping at all.
	ErrUnknownID = errors.New("anime: id is not in the mapping")
	// ErrAmbiguousID: the id names more than one entry and those entries do
	// not agree on where the episode lands, so no answer can be given for it.
	ErrAmbiguousID = errors.New("anime: id names entries that disagree")
	// ErrNoParts: the entry exists but states no AniDB episodes, so it cannot
	// be walked episode by episode. Roughly a fifth of AniList entries are
	// like this.
	ErrNoParts = errors.New("anime: entry states no AniDB episodes")
	// ErrEpisodeOutside: the episode number is outside the entry -- 0, or past
	// the number of episodes the entry covers.
	ErrEpisodeOutside = errors.New("anime: episode is outside the entry")
	// ErrUnstated: the mapping has no statement for this episode on TVDB. A
	// later release of the mapping may have one.
	ErrUnstated = errors.New("anime: nothing is stated on TVDB for this episode")
	// ErrNoTVDB: the mapping states this episode is not on TVDB. Waiting for a
	// later release will not change the answer.
	ErrNoTVDB = errors.New("anime: the episode lands nowhere on TVDB")
	// ErrNoFilm: the entry (or AniDB anime) states no TMDB movie, so it cannot
	// be answered as a film.
	ErrNoFilm = errors.New("anime: no TMDB movie is stated")
)

// Placement is one TVDB episode an anime episode is.
type Placement struct {
	// Series, Season and Episode are the coordinate on TVDB in official
	// (default) order. Series is always resolved: a placement written against
	// the anime's own series and one written against another series both
	// arrive here naming the series they are on.
	Series  int
	Season  int
	Episode int
	// TVDBEpisodeID is the TVDB episode record at that coordinate, 0 when the
	// mapping does not hold the id. TVDB episode ids are order-specific, which
	// is why the coordinate is always carried beside it.
	TVDBEpisodeID int
	// Default is true when the placement rests only on anime-lists' carry-over
	// default rather than on a stated mapping. It is not a synonym for wrong:
	// it marks the placements whose source the mapping itself does not know,
	// and a caller that needs stated placements only filters on it.
	Default bool
	// Combined is true when the anime episode this came from is several AniDB
	// episodes at once -- a combined part, where one episode of the entry is
	// every episode of the anime. Every placement of such an episode carries
	// it, so a caller can tell one coordinate that happens to have aliases
	// from an episode that is actually a whole season.
	Combined bool
}

// Resolver answers id lookups over one decoded animap document.
//
// It is safe for concurrent use. The id indexes are built once, on first use,
// so constructing a Resolver is cheap enough to do inside a refresh: the work
// is the same whether the document is freshly downloaded or already held.
type Resolver struct {
	doc *mapread.Document
	idx *mapread.Index

	// DocVersion is the document format the resolver was built from (2 or 3),
	// for logging when an answer looks wrong.
	DocVersion int

	once  sync.Once
	byMAL map[int][]int // MyAnimeList id -> its AniList entry ids
}

// New builds a resolver over a decoded document.
//
// The document is kept, not only its index: mapread answers an entry by its
// AniList id alone, and the two other directions these callers need (AniDB and
// MyAnimeList to entry) are indexable only over the entry list it holds.
func New(doc *mapread.Document) *Resolver {
	r := &Resolver{doc: doc}
	if doc != nil {
		r.idx = mapread.NewIndex(doc)
		r.DocVersion = doc.Version
	}
	return r
}

// Build is the mapread.Refresher build hook: it turns a verified release into a
// Resolver, and is the intended way to construct one in a server.
//
//	var refresher = &mapread.Refresher[*anime.Resolver]{
//		Source:  mapread.Source{Repo: "TheIntroDB/animap"},
//		Client:  httpClient,
//		Build:   anime.Build,
//		BuildID: "theintrodb-api",
//	}
func Build(f *mapread.Fetched) (*Resolver, error) {
	if f == nil || f.Document == nil {
		return nil, errors.New("anime: the fetched release carries no document")
	}
	return New(f.Document), nil
}

// OnTVDBByAniList resolves entry episode episode (1-based, in AniList order) of
// the AniList entry anilistID names.
func (r *Resolver) OnTVDBByAniList(anilistID, episode int) ([]Placement, error) {
	entry, ok := r.entry(anilistID)
	if !ok {
		return nil, fmt.Errorf("%w: anilist %d", ErrUnknownID, anilistID)
	}
	return r.placements(entry, episode)
}

// OnTVDBByAniDB resolves regular episode episode of the AniDB anime anidbID
// names.
//
// AniDB's specials are not addressed here: an AniDB episode number only means
// something inside its kind, and the callers that number episodes by AniDB mean
// the regular ones. A one-off special is reachable by its AniList entry.
func (r *Resolver) OnTVDBByAniDB(anidbID, episode int) ([]Placement, error) {
	if episode < 1 {
		return nil, fmt.Errorf("%w: anidb %d episode %d", ErrEpisodeOutside, anidbID, episode)
	}
	a, ok := r.idx.Anime(anidbID)
	if !ok {
		return nil, fmt.Errorf("%w: anidb %d", ErrUnknownID, anidbID)
	}
	// A number past the anime's last regular episode is the caller's mistake, and
	// the two ways mapread reports it read as answers it is not: a row carrying
	// AniDB's episode list yields a nowhere statement (ErrNoTVDB, documented as
	// permanent, so a mistyped number would be cached as one), and a row without
	// the list yields no episode at all (ErrUnknownID, for an anime that is
	// plainly in the mapping). A run the row names past that number is a real
	// statement about a real episode and keeps its own path.
	if last := a.Last.Of(mapread.Regular); episode > last && !coversRegular(a, episode) {
		return nil, fmt.Errorf("%w: anidb %d has %d regular episodes, episode %d asked",
			ErrEpisodeOutside, anidbID, last, episode)
	}
	st, ok := r.idx.Episode(mapread.Ref{AniDB: anidbID, Kind: mapread.Regular, Number: episode})
	if !ok {
		return nil, fmt.Errorf("%w: anidb %d", ErrUnknownID, anidbID)
	}
	return r.fromStatements(anidbID, []*mapread.Statement{st.TVDB}, false)
}

// coversRegular reports whether a regular run the row names covers episode n.
//
// It is what separates a number AniDB lists past Last.Regular -- which runs name
// with their ids and state no landing for -- from a number past the end of the
// anime: mapread answers both with no placements, and only one of them is a
// caller error. The scan is linear because a row carries a handful of runs.
func coversRegular(a mapread.Anime, n int) bool {
	for _, run := range a.Episodes {
		if run.Kind == mapread.Regular && run.Start <= n && n <= run.End {
			return true
		}
	}
	return false
}

// OnTVDBByMAL resolves entry episode episode (1-based, in AniList order) of the
// entry a MyAnimeList id names.
//
// MAL ids are not one-to-one with entries: a small set of them appear on more
// than one entry. Those are answered only when the entries agree on the
// placement, and are ErrAmbiguousID otherwise, because picking one would serve
// a neighbouring entry's episode.
func (r *Resolver) OnTVDBByMAL(malID, episode int) ([]Placement, error) {
	entries := r.entriesForMAL(malID)
	return r.fromEntries(malID, entries, episode)
}

// FilmsByAniList returns the TMDB movie ids the AniList entry anilistID names
// is, in the order the mapping states them.
//
// A movie is only answerable through TMDB: animap places films on TMDB and
// TIDB keys films on TVDB, so the id returned here is an input to a TMDB -> TVDB
// film lookup, not a TVDB id.
func (r *Resolver) FilmsByAniList(anilistID int) ([]int, error) {
	entry, ok := r.entry(anilistID)
	if !ok {
		return nil, fmt.Errorf("%w: anilist %d", ErrUnknownID, anilistID)
	}
	return r.films(entry)
}

// FilmsByMAL is FilmsByAniList for a MyAnimeList id.
func (r *Resolver) FilmsByMAL(malID int) ([]int, error) {
	entries := r.entriesForMAL(malID)
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: mal %d", ErrUnknownID, malID)
	}
	var out []int
	var firstErr error
	for _, e := range entries {
		ids, err := r.films(e)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, ids...)
	}
	out = uniqueInts(out)
	if len(out) == 0 {
		return nil, firstErr
	}
	return out, nil
}

// FilmsByAniDB is FilmsByAniList for an AniDB anime id: the movies that anime's
// own row states.
//
// The row, not the entries that hold it, because those are not the same set: an
// AniDB row can state a film that no entry links to (the answer would be
// ErrUnknownID for a movie the mapping plainly has), and an entry can hold parts
// of two anime that state different films (the answer would name both, for a
// question about one). It also ignores whatever episode range an entry selected,
// which is the only thing that matters when the question is about the anime.
func (r *Resolver) FilmsByAniDB(anidbID int) ([]int, error) {
	a, ok := r.idx.Anime(anidbID)
	if !ok {
		return nil, fmt.Errorf("%w: anidb %d", ErrUnknownID, anidbID)
	}
	var out []int
	for _, run := range a.Episodes {
		out = append(out, run.TMDBMovies...)
	}
	out = uniqueInts(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: anidb %d", ErrNoFilm, anidbID)
	}
	return out, nil
}

// Entries reports how many AniList entries the mapping carries, for a health
// check that wants to prove the document is the one it expects.
func (r *Resolver) Entries() int {
	if r == nil || r.doc == nil {
		return 0
	}
	return len(r.doc.Entries)
}

func (r *Resolver) entry(anilistID int) (mapread.Entry, bool) {
	return r.idx.Entry(anilistID)
}

func (r *Resolver) placements(entry mapread.Entry, episode int) ([]Placement, error) {
	if episode < 1 {
		return nil, fmt.Errorf("%w: episode %d", ErrEpisodeOutside, episode)
	}
	episodes := r.idx.Episodes(entry)
	if len(episodes) == 0 {
		return nil, fmt.Errorf("%w: anilist %d", ErrNoParts, entry.AniListID)
	}
	if episode > len(episodes) {
		return nil, fmt.Errorf("%w: anilist %d has %d episodes, episode %d asked",
			ErrEpisodeOutside, entry.AniListID, len(episodes), episode)
	}
	ep := episodes[episode-1]
	combined := len(ep.Refs) > 1

	statements := make([]*mapread.Statement, 0, len(ep.Refs))
	for _, ref := range ep.Refs {
		found, ok := r.idx.Episode(ref.Ref)
		if !ok {
			continue
		}
		statements = append(statements, found.TVDB)
	}
	return r.fromStatements(entry.AniListID, statements, combined)
}

// fromStatements turns one episode's per-AniDB-episode TVDB statements into
// placements. It is the single place the reading rule is applied, so the AniDB
// path (one statement) and the entry path (one per ref, several for a combined
// part) cannot drift apart.
func (r *Resolver) fromStatements(subject int, statements []*mapread.Statement, combined bool) ([]Placement, error) {
	var out []Placement
	var unstated, off bool
	for _, st := range statements {
		if st == nil {
			// A nil statement is an anime with no TVDB id at all: off TVDB.
			off = true
			continue
		}
		switch st.State {
		case mapread.Lands:
			for _, p := range st.Placements {
				out = append(out, Placement{
					Series:        p.Series,
					Season:        p.Season,
					Episode:       p.Episode,
					TVDBEpisodeID: p.ID,
					Default:       p.Default,
					Combined:      combined,
				})
			}
		case mapread.Unstated:
			unstated = true
		default: // mapread.Nowhere
		}
	}
	out = dedupePlacements(out)
	if len(out) > 0 {
		return out, nil
	}
	if unstated {
		return nil, fmt.Errorf("%w: %d", ErrUnstated, subject)
	}
	if off {
		return nil, fmt.Errorf("%w: %d", ErrNoTVDB, subject)
	}
	return nil, fmt.Errorf("%w: %d", ErrNoTVDB, subject)
}

// fromEntries answers a MAL id, which can name several entries. Entries that
// disagree about the episode's placement are an ambiguity, never a choice.
func (r *Resolver) fromEntries(subject int, entries []mapread.Entry, episode int) ([]Placement, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: %d", ErrUnknownID, subject)
	}
	var chosen []Placement
	var firstErr error
	nowhereAt := 0
	for _, e := range entries {
		got, err := r.placements(e, episode)
		if err != nil {
			// An entry stating the episode is nowhere contradicts one that places
			// it: "here" and "nowhere" cannot both be true of one episode, and
			// keeping the landing would make the answer depend on which AniList id
			// came first. Silence is not a disagreement -- ErrUnstated says the
			// mapping has nothing for the episode, and ErrNoParts and
			// ErrEpisodeOutside say the entry cannot be asked -- so those leave
			// the landing standing.
			if errors.Is(err, ErrNoTVDB) {
				nowhereAt = e.AniListID
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if chosen == nil {
			chosen = got
			continue
		}
		if !samePlacements(chosen, got) {
			return nil, fmt.Errorf("%w: %d names anilist %d and others", ErrAmbiguousID, subject, e.AniListID)
		}
	}
	if chosen != nil && nowhereAt != 0 {
		return nil, fmt.Errorf("%w: %d names anilist %d, which places the episode nowhere on TVDB",
			ErrAmbiguousID, subject, nowhereAt)
	}
	if chosen == nil {
		return nil, firstErr
	}
	return chosen, nil
}

func (r *Resolver) films(entry mapread.Entry) ([]int, error) {
	var out []int
	for _, alias := range r.idx.Movies(entry) {
		out = append(out, alias...)
	}
	out = uniqueInts(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: anilist %d", ErrNoFilm, entry.AniListID)
	}
	return out, nil
}

// entriesForMAL reads the reverse index, which mapread does not answer by
// design: an entry is reachable by its AniList id only, and a MyAnimeList id is
// the other direction this package is asked for. AniDB ids need no such index --
// mapread answers those rows directly, and the AniDB questions are about the row
// rather than about the entries that hold it.
func (r *Resolver) entriesForMAL(malID int) []mapread.Entry {
	r.buildIndexes()
	var out []mapread.Entry
	for _, anilistID := range r.byMAL[malID] {
		if e, ok := r.idx.Entry(anilistID); ok {
			out = append(out, e)
		}
	}
	return out
}

func (r *Resolver) buildIndexes() {
	r.once.Do(func() {
		r.byMAL = make(map[int][]int)
		for _, e := range r.doc.Entries {
			if e.IDs == nil {
				continue
			}
			for _, malID := range e.IDs.MAL {
				r.byMAL[malID] = append(r.byMAL[malID], e.AniListID)
			}
		}
		for id := range r.byMAL {
			sort.Ints(r.byMAL[id])
		}
	})
}

// dedupePlacements drops repeats of one coordinate. A stated placement replaces
// a default one outright, including its TVDB episode id: two targets naming the
// same TVDB episode are one placement, and the default is the one that guessed.
func dedupePlacements(in []Placement) []Placement {
	if len(in) < 2 {
		return in
	}
	out := in[:0]
	at := make(map[[3]int]int, len(in))
	for _, p := range in {
		key := [3]int{p.Series, p.Season, p.Episode}
		i, seen := at[key]
		if !seen {
			at[key] = len(out)
			out = append(out, p)
			continue
		}
		switch {
		case out[i].Default && !p.Default:
			p.Combined = p.Combined || out[i].Combined
			out[i] = p
		default:
			// Same precedence on both sides: a stated placement against a stated
			// one, or two defaults. Anything else was the case above.
			equal := out[i].Default == p.Default
			out[i].Combined = out[i].Combined || p.Combined
			out[i].Default = out[i].Default && p.Default
			// A default placement's episode id is the id of the guess, so it may
			// not fill the id of a stated one: that would make the answer depend
			// on the order the targets are written in, since the stated-before-
			// default order replaces the default outright and leaves the id 0.
			if equal && out[i].TVDBEpisodeID == 0 {
				out[i].TVDBEpisodeID = p.TVDBEpisodeID
			}
		}
	}
	return out
}

// placementKey is every field a caller receives about a placement. Agreement is
// compared over all of it, not only the coordinate: two entries can share
// S1E1 and still disagree on the TVDB episode id or on whether the episode is a
// combined part, and keeping the first entry's metadata would make the answer
// depend on AniList id order instead of on the mapping.
type placementKey struct {
	series, season, episode, episodeID int
	def, combined                      bool
}

func keyOf(p Placement) placementKey {
	return placementKey{p.Series, p.Season, p.Episode, p.TVDBEpisodeID, p.Default, p.Combined}
}

func samePlacements(a, b []Placement) bool {
	if len(a) != len(b) {
		return false
	}
	index := make(map[placementKey]int, len(a))
	for _, p := range a {
		index[keyOf(p)]++
	}
	for _, p := range b {
		k := keyOf(p)
		if index[k] == 0 {
			return false
		}
		index[k]--
	}
	return true
}

func uniqueInts(in []int) []int {
	if len(in) < 2 {
		return in
	}
	seen := make(map[int]struct{}, len(in))
	out := in[:0]
	for _, v := range in {
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
