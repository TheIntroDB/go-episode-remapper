// SPDX-License-Identifier: MIT
// Copyright (C) 2026 TheIntroDB

package anime

import (
	"errors"
	"os"
	"testing"

	"github.com/cplieger/animap/mapread"
)

// The fixtures are documents built in memory rather than decoded, because these
// tests are about the reading this package does, not about mapread's decode
// rules -- those have their own tests upstream. Two shapes still have to be the
// published ones, or the fixture tests nothing: a target's episode is the run's
// FIRST episode (the index offsets the rest), and a target's episode ids are
// aligned with the run, one per episode.

func targets(ts ...mapread.Target) *[]mapread.Target { return &ts }

// tgt is a target for a run of n episodes starting at (season, episode), with
// TVDB episode ids firstID, firstID+1, ... -- what the mapping publishes for a
// run whose episodes are known.
func tgt(season, episode, n, firstID int) mapread.Target {
	ids := make([]int, n)
	for i := range ids {
		ids[i] = firstID + i
	}
	return mapread.Target{Season: season, Episode: episode, EpisodeIDs: ids}
}

// tgtNoIDs is a target on a run whose TVDB episode records the mapping does not
// hold.
func tgtNoIDs(season, episode int) mapread.Target {
	return mapread.Target{Season: season, Episode: episode}
}

func dflt(t mapread.Target) mapread.Target {
	t.Default = true
	return t
}

func run(kind mapread.Kind, start, end int, ts *[]mapread.Target) mapread.Run {
	return mapread.Run{Kind: kind, Start: start, End: end, TVDB: ts}
}

func anime(anidbID, tvdbID int, runs ...mapread.Run) mapread.Anime {
	last := 0
	for _, r := range runs {
		if r.End > last {
			last = r.End
		}
	}
	return mapread.Anime{
		AniDBID:        anidbID,
		Type:           "TV",
		TVDBID:         tvdbID,
		Last:           mapread.Last{Regular: last},
		EpisodesListed: true,
		Episodes:       runs,
	}
}

func entry(anilistID int, ids mapread.IDs, parts ...mapread.Part) mapread.Entry {
	return mapread.Entry{AniListID: anilistID, Type: "TV", IDs: &ids, Parts: parts}
}

func part(anidbID int) mapread.Part {
	return mapread.Part{AniDBID: anidbID, Kind: mapread.Regular}
}

func combinedPart(anidbID int) mapread.Part {
	return mapread.Part{AniDBID: anidbID, Kind: mapread.Regular, Combined: true}
}

func doc(entries []mapread.Entry, animes ...mapread.Anime) *mapread.Document {
	return &mapread.Document{Version: 2, Anime: animes, Entries: entries}
}

// bepop is the shape the real mapping has for AniList 1: the entry's episode 1
// is AniDB episode 1, which lands on TVDB official S1E13 of series 76885.
func bepop() *mapread.Document {
	return doc(
		[]mapread.Entry{entry(1, mapread.IDs{AniDB: []int{23}, MAL: []int{1}}, part(23))},
		anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
	)
}

func mustPlacements(t *testing.T, got []Placement, err error) []Placement {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return got
}

func TestOnTVDBByAniList_AnswersTheCoordinateAndTheEpisodeID(t *testing.T) {
	p1, err := New(bepop()).OnTVDBByAniList(1, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 {
		t.Fatalf("placements = %d, want 1: %+v", len(got), got)
	}
	want := Placement{Series: 76885, Season: 1, Episode: 13, TVDBEpisodeID: 219120}
	if got[0] != want {
		t.Errorf("placement = %+v, want %+v", got[0], want)
	}
}

func TestOnTVDBByAniList_FollowsTheRunOffset(t *testing.T) {
	// Episode 3 of the entry is AniDB 3, which is S1E15 with id 219122: the run's
	// offset applies to every episode it covers, not only to its first one.
	p1, err := New(bepop()).OnTVDBByAniList(1, 3)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 || got[0].Season != 1 || got[0].Episode != 15 {
		t.Fatalf("placements = %+v, want one at S1E15", got)
	}
	if got[0].TVDBEpisodeID != 219122 {
		t.Errorf("TVDB episode id = %d, want 219122", got[0].TVDBEpisodeID)
	}
}

func TestOnTVDBByAniDB_MatchesTheEntryPath(t *testing.T) {
	r := New(bepop())
	p1, err := r.OnTVDBByAniList(1, 1)
	byEntry := mustPlacements(t, p1, err)
	p2, err := r.OnTVDBByAniDB(23, 1)
	byAniDB := mustPlacements(t, p2, err)
	if len(byEntry) != 1 || len(byAniDB) != 1 || byEntry[0] != byAniDB[0] {
		t.Fatalf("anidb path %+v disagrees with entry path %+v", byAniDB, byEntry)
	}
}

func TestOnTVDBByAniDB_RejectsEpisodeZero(t *testing.T) {
	if _, err := New(bepop()).OnTVDBByAniDB(23, 0); !errors.Is(err, ErrEpisodeOutside) {
		t.Fatalf("err = %v, want ErrEpisodeOutside", err)
	}
}

func TestOnTVDBByAniDB_UnknownAnime(t *testing.T) {
	if _, err := New(bepop()).OnTVDBByAniDB(999, 1); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("err = %v, want ErrUnknownID", err)
	}
}

func TestOnTVDBByAniList_UnknownEntry(t *testing.T) {
	if _, err := New(bepop()).OnTVDBByAniList(2, 1); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("err = %v, want ErrUnknownID", err)
	}
}

func TestOnTVDBByAniList_EpisodePastTheEntry(t *testing.T) {
	// The mapping says the entry covers three episodes; asking for a fourth is
	// the caller's mistake, not a mapping gap, so it must not look like one.
	d := doc(
		[]mapread.Entry{entry(5, mapread.IDs{AniDB: []int{50}}, part(50))},
		anime(50, 900, run(mapread.Regular, 1, 3, targets(tgt(1, 1, 3, 1)))),
	)
	if _, err := New(d).OnTVDBByAniList(5, 4); !errors.Is(err, ErrEpisodeOutside) {
		t.Fatalf("err = %v, want ErrEpisodeOutside", err)
	}
	if _, err := New(d).OnTVDBByAniList(5, 0); !errors.Is(err, ErrEpisodeOutside) {
		t.Fatalf("episode 0: err = %v, want ErrEpisodeOutside", err)
	}
}

func TestOnTVDBByAniList_NoPartsIsItsOwnAnswer(t *testing.T) {
	// 4,425 of the 21,272 entries in the 2026-12-21 release are like this: the
	// ids are known, the episodes are not. It has to be distinguishable from an
	// episode that lands nowhere, because only one of them can change.
	d := doc([]mapread.Entry{entry(7, mapread.IDs{AniDB: []int{70}, MAL: []int{700}})})
	if _, err := New(d).OnTVDBByAniList(7, 1); !errors.Is(err, ErrNoParts) {
		t.Fatalf("err = %v, want ErrNoParts", err)
	}
}

func TestOnTVDBByAniList_NothingStatedIsNotNowhere(t *testing.T) {
	// A run without the tvdb member states nothing; an empty list states that
	// the episode is nowhere on TVDB. A caller retries the first and stops on
	// the second.
	stated := doc(
		[]mapread.Entry{entry(8, mapread.IDs{AniDB: []int{80}}, part(80))},
		anime(80, 901, run(mapread.Regular, 1, 5, nil)),
	)
	if _, err := New(stated).OnTVDBByAniList(8, 2); !errors.Is(err, ErrUnstated) {
		t.Errorf("unstated: err = %v, want ErrUnstated", err)
	}

	nowhere := doc(
		[]mapread.Entry{entry(9, mapread.IDs{AniDB: []int{90}}, part(90))},
		anime(90, 902, run(mapread.Regular, 1, 5, targets())),
	)
	if _, err := New(nowhere).OnTVDBByAniList(9, 2); !errors.Is(err, ErrNoTVDB) {
		t.Errorf("nowhere: err = %v, want ErrNoTVDB", err)
	}
}

func TestOnTVDBByAniList_AnimeWithoutATVDBIDIsNowhere(t *testing.T) {
	// The 6,380 rows with no tvdb_id: nothing to place the episode on, whatever
	// the run says.
	d := doc(
		[]mapread.Entry{entry(10, mapread.IDs{AniDB: []int{100}}, part(100))},
		anime(100, 0, run(mapread.Regular, 1, 4, nil)),
	)
	if _, err := New(d).OnTVDBByAniList(10, 2); !errors.Is(err, ErrNoTVDB) {
		t.Fatalf("err = %v, want ErrNoTVDB", err)
	}
}

func TestOnTVDBByAniList_DefaultPlacementIsFlaggedNotHidden(t *testing.T) {
	// A placement that rests only on anime-lists' carry-over default is still an
	// answer; hiding it here would push the decision into every caller.
	d := doc(
		[]mapread.Entry{entry(11, mapread.IDs{AniDB: []int{110}}, part(110))},
		anime(110, 903, run(mapread.Regular, 1, 2, targets(dflt(tgt(1, 1, 2, 1))))),
	)
	p1, err := New(d).OnTVDBByAniList(11, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 || !got[0].Default {
		t.Fatalf("placements = %+v, want one default placement", got)
	}
}

func TestOnTVDBByAniList_DoubleEpisodeReturnsBothTVDBEpisodes(t *testing.T) {
	// One AniDB episode filed against two TVDB episodes: the caller decides which
	// to try, so both have to arrive, in the mapping's order.
	d := doc(
		[]mapread.Entry{entry(12, mapread.IDs{AniDB: []int{120}}, part(120))},
		anime(120, 904, run(mapread.Regular, 1, 2, targets(
			tgt(1, 1, 2, 100),
			tgt(1, 2, 2, 200),
		))),
	)
	p1, err := New(d).OnTVDBByAniList(12, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 2 || got[0].Episode != 1 || got[1].Episode != 2 {
		t.Fatalf("placements = %+v, want S1E1 and S1E2", got)
	}
	if got[0].TVDBEpisodeID != 100 || got[1].TVDBEpisodeID != 200 {
		t.Errorf("ids = %d, %d, want 100, 200", got[0].TVDBEpisodeID, got[1].TVDBEpisodeID)
	}
}

func TestOnTVDBByAniList_TwoTargetsNamingOneEpisodeCollapse(t *testing.T) {
	// The same coordinate twice is one placement, and the stated target wins
	// outright: a caller filtering on Default must not drop a coordinate that a
	// stated target names, and must not keep the default's guessed episode id.
	d := doc(
		[]mapread.Entry{entry(13, mapread.IDs{AniDB: []int{130}}, part(130))},
		anime(130, 905, run(mapread.Regular, 1, 2, targets(
			dflt(tgt(1, 1, 2, 10)),
			tgt(1, 1, 2, 55),
		))),
	)
	p1, err := New(d).OnTVDBByAniList(13, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 {
		t.Fatalf("placements = %+v, want one", got)
	}
	if got[0].Default {
		t.Error("placement is flagged Default although a stated target names it")
	}
	if got[0].TVDBEpisodeID != 55 {
		t.Errorf("TVDBEpisodeID = %d, want 55 from the stated target", got[0].TVDBEpisodeID)
	}
}

func TestOnTVDBByAniList_CombinedEpisodeIsFlagged(t *testing.T) {
	// One entry episode that is several AniDB episodes. Three entries in the
	// current release are like this, and a caller that treats the first
	// placement as "the" episode serves one episode's segments for a whole arc.
	d := doc(
		[]mapread.Entry{entry(14, mapread.IDs{AniDB: []int{140}}, combinedPart(140))},
		anime(140, 906, run(mapread.Regular, 1, 3, targets(tgt(1, 1, 3, 7)))),
	)
	p1, err := New(d).OnTVDBByAniList(14, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 3 {
		t.Fatalf("placements = %d, want 3: %+v", len(got), got)
	}
	for _, p := range got {
		if !p.Combined {
			t.Errorf("placement %+v is not flagged Combined", p)
		}
	}
}

func TestOnTVDBByAniList_TwoPartsConcatenate(t *testing.T) {
	// Episode numbering runs across parts in part order, so part two's first
	// episode is episode 3 of the entry, not episode 1 of anything.
	d := doc(
		[]mapread.Entry{entry(20, mapread.IDs{AniDB: []int{201, 202}}, part(201), part(202))},
		anime(201, 910, run(mapread.Regular, 1, 2, targets(tgt(1, 1, 2, 1)))),
		anime(202, 911, run(mapread.Regular, 1, 2, targets(tgt(2, 5, 2, 50)))),
	)
	p1, err := New(d).OnTVDBByAniList(20, 3)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 || got[0].Series != 911 || got[0].Season != 2 || got[0].Episode != 5 {
		t.Fatalf("placements = %+v, want one at 911 S2E5", got)
	}
}

func TestOnTVDBByMAL_AgreeingEntriesAnswerOnce(t *testing.T) {
	// One MAL id on two entries that place the episode identically is not an
	// ambiguity: there is one answer.
	d := doc(
		[]mapread.Entry{
			entry(15, mapread.IDs{AniDB: []int{150}, MAL: []int{1500}}, part(150)),
			entry(16, mapread.IDs{AniDB: []int{150}, MAL: []int{1500}}, part(150)),
		},
		anime(150, 907, run(mapread.Regular, 1, 2, targets(tgt(2, 5, 2, 1)))),
	)
	p1, err := New(d).OnTVDBByMAL(1500, 1)
	got := mustPlacements(t, p1, err)
	if len(got) != 1 || got[0].Season != 2 || got[0].Episode != 5 {
		t.Fatalf("placements = %+v, want one at S2E5", got)
	}
}

func TestOnTVDBByMAL_DisagreeingEntriesAreAmbiguous(t *testing.T) {
	// 24 MAL ids in the current release sit on more than one entry. When those
	// entries place the episode differently, picking one would serve a
	// neighbour's episode silently, which is worse than not answering.
	d := doc(
		[]mapread.Entry{
			entry(17, mapread.IDs{AniDB: []int{170}, MAL: []int{1700}}, part(170)),
			entry(18, mapread.IDs{AniDB: []int{171}, MAL: []int{1700}}, part(171)),
		},
		anime(170, 908, run(mapread.Regular, 1, 2, targets(tgt(1, 1, 2, 1)))),
		anime(171, 909, run(mapread.Regular, 1, 2, targets(tgt(3, 4, 2, 1)))),
	)
	if _, err := New(d).OnTVDBByMAL(1700, 1); !errors.Is(err, ErrAmbiguousID) {
		t.Fatalf("err = %v, want ErrAmbiguousID", err)
	}
}

func TestOnTVDBByMAL_Unknown(t *testing.T) {
	if _, err := New(bepop()).OnTVDBByMAL(424242, 1); !errors.Is(err, ErrUnknownID) {
		t.Fatalf("err = %v, want ErrUnknownID", err)
	}
}

func TestFilms_AreTheTMDBMoviesTheEntryStates(t *testing.T) {
	d := doc(
		[]mapread.Entry{entry(19, mapread.IDs{AniDB: []int{190}, MAL: []int{1900}}, part(190))},
		anime(190, 0, mapread.Run{Kind: mapread.Regular, Start: 1, End: 1,
			TMDBMovies: []int{12345, 12346}}),
	)
	got, err := New(d).FilmsByAniList(19)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0] != 12345 || got[1] != 12346 {
		t.Fatalf("films = %v, want [12345 12346]", got)
	}
	if byMAL, err := New(d).FilmsByMAL(1900); err != nil || len(byMAL) != 2 {
		t.Fatalf("FilmsByMAL = %v, %v", byMAL, err)
	}
	if byAniDB, err := New(d).FilmsByAniDB(190); err != nil || len(byAniDB) != 2 {
		t.Fatalf("FilmsByAniDB = %v, %v", byAniDB, err)
	}
}

func TestFilms_NoMovieStated(t *testing.T) {
	if _, err := New(bepop()).FilmsByAniList(1); !errors.Is(err, ErrNoFilm) {
		t.Fatalf("err = %v, want ErrNoFilm", err)
	}
}

func TestResolver_IsSafeForConcurrentUse(t *testing.T) {
	// The reverse indexes are built on first use and the package promises a
	// resolver is shareable: concurrent first calls must neither race nor redo it.
	r := New(bepop())
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			if _, err := r.OnTVDBByMAL(1, 1); err != nil {
				t.Errorf("OnTVDBByMAL: %v", err)
			}
			if _, err := r.OnTVDBByAniDB(23, 1); err != nil {
				t.Errorf("OnTVDBByAniDB: %v", err)
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

// TestAgainstTheRealRelease runs the same questions against the published
// document when one is on disk, which is what catches a reading that agrees with
// these fixtures and not with animap itself. Point ANIMAP_FILE at a downloaded
// animap.json to enable it.
func TestAgainstTheRealRelease(t *testing.T) {
	path := os.Getenv("ANIMAP_FILE")
	if path == "" {
		t.Skip("set ANIMAP_FILE to a downloaded animap.json to run this")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	document, err := mapread.Decode(f, mapread.Limits{})
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	r := New(document)
	if r.Entries() < 1000 {
		t.Fatalf("entries = %d, want a full document", r.Entries())
	}

	// AniList 1 is Cowboy Bebop: AniDB 23, TVDB 76885, episode 1 at S1E13.
	p1, err := r.OnTVDBByAniList(1, 1)
	got := mustPlacements(t, p1, err)
	if len(got) == 0 || got[0].Series != 76885 || got[0].Season != 1 || got[0].Episode != 13 {
		t.Fatalf("anilist 1 ep 1 = %+v, want S1E13 of 76885", got)
	}
	if got[0].TVDBEpisodeID != 219120 {
		t.Errorf("TVDB episode id = %d, want 219120", got[0].TVDBEpisodeID)
	}
	// The AniDB path has to agree with the entry path on the same episode...
	p2, err := r.OnTVDBByAniDB(23, 1)
	byAniDB := mustPlacements(t, p2, err)
	if len(byAniDB) == 0 || byAniDB[0] != got[0] {
		t.Fatalf("anidb 23 ep 1 = %+v, want %+v", byAniDB, got[0])
	}
	// ...and so does the MAL path, since the three ids name one anime.
	p3, err := r.OnTVDBByMAL(1, 1)
	byMAL := mustPlacements(t, p3, err)
	if len(byMAL) == 0 || byMAL[0] != got[0] {
		t.Fatalf("mal 1 ep 1 = %+v, want %+v", byMAL, got[0])
	}
	// AniList 113415 is Jujutsu Kaisen: AniDB 15275, TVDB 377543.
	p4, err := r.OnTVDBByAniList(113415, 1)
	if jjk := mustPlacements(t, p4, err); len(jjk) == 0 || jjk[0].Series != 377543 {
		t.Fatalf("anilist 113415 ep 1 = %+v, want series 377543", jjk)
	}
}

// A number past the anime's last regular episode is the caller's mistake, and it
// has to arrive as one however the row is shaped: with AniDB's episode list read
// mapread answers a nowhere statement (ErrNoTVDB, which the package documents as
// permanent), and without it, no episode at all (ErrUnknownID, for an anime that
// is plainly in the mapping). A mistyped number cached as a permanent miss is the
// cost of getting this wrong.
func TestOnTVDBByAniDB_PastTheLastRegularEpisodeIsOutside(t *testing.T) {
	listed := doc(nil, anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))))
	if _, err := New(listed).OnTVDBByAniDB(23, 27); !errors.Is(err, ErrEpisodeOutside) {
		t.Errorf("row with AniDB's list: err = %v, want ErrEpisodeOutside", err)
	}

	unlisted := anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120))))
	unlisted.EpisodesListed = false
	if _, err := New(doc(nil, unlisted)).OnTVDBByAniDB(23, 27); !errors.Is(err, ErrEpisodeOutside) {
		t.Errorf("row without AniDB's list: err = %v, want ErrEpisodeOutside", err)
	}

	// The last episode number itself is a real question, not an out-of-range one,
	// and its answer is the run's.
	p, err := New(listed).OnTVDBByAniDB(23, 26)
	got := mustPlacements(t, p, err)
	if len(got) != 1 || got[0].Episode != 38 {
		t.Fatalf("episode 26 = %+v, want S1E38", got)
	}
}

// A run the mapping names past Last.Regular is a real statement about a real
// episode -- AniDB lists episodes the mapping places nowhere -- and it must not
// be flattened into "outside the anime".
func TestOnTVDBByAniDB_CoveredRunPastTheLastIsAnswered(t *testing.T) {
	nowhere := anime(23, 76885,
		run(mapread.Regular, 1, 2, targets(tgt(1, 1, 2, 100))),
		run(mapread.Regular, 27, 27, targets()))
	nowhere.Last = mapread.Last{Regular: 2}
	if _, err := New(doc(nil, nowhere)).OnTVDBByAniDB(23, 27); !errors.Is(err, ErrNoTVDB) {
		t.Fatalf("covering run stating nowhere: err = %v, want ErrNoTVDB", err)
	}

	lands := anime(23, 76885,
		run(mapread.Regular, 1, 2, targets(tgt(1, 1, 2, 100))),
		run(mapread.Regular, 27, 27, targets(tgt(2, 1, 1, 500))))
	lands.Last = mapread.Last{Regular: 2}
	p, err := New(doc(nil, lands)).OnTVDBByAniDB(23, 27)
	got := mustPlacements(t, p, err)
	if len(got) != 1 || got[0].Season != 2 || got[0].Episode != 1 {
		t.Fatalf("covering run that lands = %+v, want S2E1", got)
	}
}

func TestFilmsByAniDB_ReadsTheAnimeRowNotTheEntries(t *testing.T) {
	// A row can state a film no entry links to; the question is about the anime,
	// so the answer cannot depend on whether somebody made an entry for it.
	orphan := anime(190, 0, mapread.Run{Kind: mapread.Regular, Start: 1, End: 1,
		TMDBMovies: []int{12345}})
	got, err := New(doc(nil, orphan)).FilmsByAniDB(190)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 || got[0] != 12345 {
		t.Fatalf("films = %v, want [12345]", got)
	}

	// An entry holding two anime states both of their films; asking about one
	// anime must not answer with the other's.
	twoParts := doc(
		[]mapread.Entry{entry(19, mapread.IDs{MAL: []int{1900}}, part(190), part(191))},
		anime(190, 0, mapread.Run{Kind: mapread.Regular, Start: 1, End: 1, TMDBMovies: []int{12345}}),
		anime(191, 0, mapread.Run{Kind: mapread.Regular, Start: 1, End: 1, TMDBMovies: []int{12346}}),
	)
	one, err := New(twoParts).FilmsByAniDB(190)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(one) != 1 || one[0] != 12345 {
		t.Fatalf("anidb 190 films = %v, want [12345] alone", one)
	}
	// ...while the entry path still answers with both, which is what it is for.
	both, err := New(twoParts).FilmsByAniList(19)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(both) != 2 {
		t.Fatalf("anilist 19 films = %v, want both", both)
	}
}

// "Somewhere" and "nowhere" cannot both be true of one episode of one anime. A
// MAL id on entries that split that way is ambiguous, not the first entry's
// answer.
func TestOnTVDBByMAL_NowhereAgainstALandingIsAmbiguous(t *testing.T) {
	d := doc(
		[]mapread.Entry{
			entry(1, mapread.IDs{MAL: []int{1700}}, part(23)),
			entry(2, mapread.IDs{MAL: []int{1700}}, part(24)),
		},
		anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
		anime(24, 76886, run(mapread.Regular, 1, 12, targets())),
	)
	if _, err := New(d).OnTVDBByMAL(1700, 1); !errors.Is(err, ErrAmbiguousID) {
		t.Fatalf("err = %v, want ErrAmbiguousID", err)
	}
	// Silence is not disagreement: an entry with nothing stated for the episode
	// leaves the other entry's landing standing.
	silent := doc(
		[]mapread.Entry{
			entry(1, mapread.IDs{MAL: []int{1700}}, part(23)),
			entry(2, mapread.IDs{MAL: []int{1700}}, part(24)),
		},
		anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
		anime(24, 76886, run(mapread.Regular, 1, 12, nil)),
	)
	p, err := New(silent).OnTVDBByMAL(1700, 1)
	got := mustPlacements(t, p, err)
	if len(got) != 1 || got[0].Season != 1 || got[0].Episode != 13 {
		t.Fatalf("placements = %+v, want the S1E13 the stating entry names", got)
	}
}

// Two entries can agree on the coordinate and disagree on what a caller is told
// about it. The answer must then be ambiguity, not whichever entry AniList id
// order put first.
func TestOnTVDBByMAL_MetadataDisagreementIsAmbiguous(t *testing.T) {
	ids := doc(
		[]mapread.Entry{
			entry(1, mapread.IDs{MAL: []int{1700}}, part(23)),
			entry(2, mapread.IDs{MAL: []int{1700}}, part(24)),
		},
		anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgtNoIDs(1, 13)))),
		anime(24, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
	)
	if _, err := New(ids).OnTVDBByMAL(1700, 1); !errors.Is(err, ErrAmbiguousID) {
		t.Errorf("episode id disagrees: err = %v, want ErrAmbiguousID", err)
	}

	combined := doc(
		[]mapread.Entry{
			entry(1, mapread.IDs{MAL: []int{1700}}, combinedPart(23)),
			entry(2, mapread.IDs{MAL: []int{1700}}, part(24)),
		},
		anime(23, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
		anime(24, 76885, run(mapread.Regular, 1, 26, targets(tgt(1, 13, 26, 219120)))),
	)
	if _, err := New(combined).OnTVDBByMAL(1700, 1); !errors.Is(err, ErrAmbiguousID) {
		t.Errorf("combined disagrees: err = %v, want ErrAmbiguousID", err)
	}
}

// A default placement's episode id is the id of the guess. Letting it fill a
// stated placement's missing id would make the answer depend on the order the
// row's runs are written in: stated-then-default would carry 55, and
// default-then-stated would carry 0.
func TestCombinedEpisode_StatedBeforeDefaultDoesNotInheritTheDefaultID(t *testing.T) {
	stated := run(mapread.Regular, 1, 1, targets(tgtNoIDs(1, 1)))
	byDefault := run(mapread.Regular, 2, 2, targets(dflt(tgt(1, 1, 1, 55))))
	for name, runs := range map[string][]mapread.Run{
		"stated first":  {stated, byDefault},
		"default first": {byDefault, stated},
	} {
		d := doc(
			[]mapread.Entry{entry(1, mapread.IDs{AniDB: []int{23}}, combinedPart(23))},
			anime(23, 76885, runs...),
		)
		p, err := New(d).OnTVDBByAniList(1, 1)
		got := mustPlacements(t, p, err)
		want := Placement{Series: 76885, Season: 1, Episode: 1, Combined: true}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: placements = %+v, want %+v", name, got, want)
		}
	}
}
