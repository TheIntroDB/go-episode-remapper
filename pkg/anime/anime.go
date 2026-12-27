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

	once    sync.Once
	byAniDB map[int][]int // AniDB anime id -> its AniList entry ids
	byMAL   map[int][]int // MyAnimeList id -> its AniList entry ids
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
	st, ok := r.idx.Episode(mapread.Ref{AniDB: anidbID, Kind: mapread.Regular, Number: episode})
	if !ok {
		return nil, fmt.Errorf("%w: anidb %d", ErrUnknownID, anidbID)
	}
	return r.fromStatements(anidbID, []*mapread.Statement{st.TVDB}, false)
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

// FilmsByAniDB is FilmsByAniList for an AniDB anime id.
func (r *Resolver) FilmsByAniDB(anidbID int) ([]int, error) {
	owned := r.entriesForAniDB(anidbID)
	if len(owned) == 0 {
		return nil, fmt.Errorf("%w: anidb %d", ErrUnknownID, anidbID)
	}
	var out []int
	var firstErr error
	for _, e := range owned {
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
	for _, e := range entries {
		got, err := r.placements(e, episode)
		if err != nil {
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

// entriesForMAL and entriesForAniDB read the reverse indexes, which mapread does
// not answer by design: an entry is reachable by its AniList id only, and these
// are the other two directions the callers need.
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

func (r *Resolver) entriesForAniDB(anidbID int) []mapread.Entry {
	r.buildIndexes()
	var out []mapread.Entry
	for _, anilistID := range r.byAniDB[anidbID] {
		if e, ok := r.idx.Entry(anilistID); ok {
			out = append(out, e)
		}
	}
	return out
}

func (r *Resolver) buildIndexes() {
	r.once.Do(func() {
		r.byAniDB = make(map[int][]int)
		r.byMAL = make(map[int][]int)
		for _, e := range r.doc.Entries {
			seen := make(map[int]struct{}, len(e.Parts))
			for _, p := range e.Parts {
				if _, dup := seen[p.AniDBID]; dup {
					continue
				}
				seen[p.AniDBID] = struct{}{}
				r.byAniDB[p.AniDBID] = append(r.byAniDB[p.AniDBID], e.AniListID)
			}
			if e.IDs == nil {
				continue
			}
			for _, malID := range e.IDs.MAL {
				r.byMAL[malID] = append(r.byMAL[malID], e.AniListID)
			}
		}
		for _, m := range []map[int][]int{r.byAniDB, r.byMAL} {
			for id := range m {
				sort.Ints(m[id])
			}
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
			out[i].Combined = out[i].Combined || p.Combined
			out[i].Default = out[i].Default && p.Default
			if out[i].TVDBEpisodeID == 0 {
				out[i].TVDBEpisodeID = p.TVDBEpisodeID
			}
		}
	}
	return out
}

func samePlacements(a, b []Placement) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(p Placement) [4]int { return [4]int{p.Series, p.Season, p.Episode, boolInt(p.Default)} }
	index := make(map[[4]int]int, len(a))
	for _, p := range a {
		index[key(p)]++
	}
	for _, p := range b {
		k := key(p)
		if index[k] == 0 {
			return false
		}
		index[k]--
	}
	return true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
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
