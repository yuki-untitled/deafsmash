package store

import (
	"sort"
	"time"

	"github.com/yuki-untitled/deafsmash/internal/bracket"
)

// MatchState は、画面に出す試合の状態。
type MatchState string

const (
	StateWaiting MatchState = "waiting" // 2 人がまだ決まっていない
	StateQueued  MatchState = "queued"  // 2 人が決まって、台が空くのを待っている
	StateCalled  MatchState = "called"  // 呼び出し中（台に割り当てた）
	StatePlaying MatchState = "playing" // 対戦中
	StateDone    MatchState = "done"
	StateSkipped MatchState = "skipped"
)

// Player は、試合の枠の人。
type Player struct {
	Seed  int // 0: まだ決まっていない、-1: 空き（不戦勝）
	Name  string
	Token string
}

func (p Player) Known() bool { return p.Seed > 0 }

// MatchView は、画面に出す 1 試合。
type MatchView struct {
	Index     int
	Number    int
	Label     string
	Side      bracket.Side
	Round     int
	Players   [2]Player
	State     MatchState
	Winner    int // 枠の番号（終わったとき。それ以外は -1）
	Result    *MatchResult
	Setup     int
	CalledAt  time.Time
	StartedAt time.Time
	Bye       bool
}

// Minutes は、呼び出し中なら呼んでからの分、対戦中なら始まってからの分。
func (m MatchView) Minutes(now time.Time) int {
	switch m.State {
	case StateCalled:
		return int(now.Sub(m.CalledAt).Minutes())
	case StatePlaying:
		return int(now.Sub(m.StartedAt).Minutes())
	}
	return 0
}

// SetupView は、画面に出す 1 台。
type SetupView struct {
	Setup
	Match *MatchView
}

// View は、画面に出す大会の状態（その時点の写し）。
type View struct {
	Tournament
	Now       time.Time
	Matches   []MatchView // 実際に行う試合（不戦勝を除く）、番号順
	All       []MatchView // 不戦勝も含む全部（Defs の順）
	SetupList []SetupView
	Called    []MatchView // 呼び出し中・対戦中（呼んだ順）
	Queue     []MatchView // 台が空くのを待っている（番号順）
	Recent    []MatchView // 最近終わった試合（新しい順）
	Champion  string
	Places    []PlaceView
}

// DoneCount は、終わった試合（不戦勝を除く）の数。トップの進み具合に使う。
func (v View) DoneCount() int {
	n := 0
	for _, m := range v.Matches {
		if m.State == StateDone {
			n++
		}
	}
	return n
}

type PlaceView struct {
	Rank int
	Name string
}

// View は、今の状態を画面用にまとめる。
func (s *Store) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, _ := clone(s.t)
	v := View{Tournament: t, Now: s.now()}
	if t.Phase == PhaseEntry || len(t.Defs) == 0 {
		for _, st := range t.Setups {
			v.SetupList = append(v.SetupList, SetupView{Setup: st})
		}
		return v
	}
	ms := resolve(&t)
	player := func(seed int) Player {
		if seed > 0 && seed <= len(t.Entrants) {
			e := t.Entrants[seed-1]
			return Player{Seed: seed, Name: e.Name, Token: e.Token}
		}
		return Player{Seed: seed}
	}
	for i, m := range ms {
		mv := MatchView{Index: i, Number: m.Number, Label: m.Label(t.Defs), Side: m.Side, Round: m.Round,
			Players: [2]Player{player(m.Players[0]), player(m.Players[1])}, Winner: -1, Bye: m.Bye}
		switch m.Status {
		case bracket.Waiting:
			mv.State = StateWaiting
		case bracket.Skipped:
			mv.State = StateSkipped
		case bracket.Done:
			mv.State = StateDone
			r := t.Results[i]
			mv.Result = &r
			mv.Winner = r.Winner
		case bracket.Ready:
			mv.State = StateQueued
			if a, ok := t.Assignments[i]; ok {
				mv.Setup, mv.CalledAt, mv.StartedAt = a.Setup, a.CalledAt, a.StartedAt
				mv.State = StateCalled
				if !a.StartedAt.IsZero() {
					mv.State = StatePlaying
				}
			}
		}
		v.All = append(v.All, mv)
		if !m.Bye {
			v.Matches = append(v.Matches, mv)
		}
	}
	sort.Slice(v.Matches, func(a, b int) bool { return v.Matches[a].Number < v.Matches[b].Number })
	bySetup := map[int]*MatchView{}
	for k := range v.Matches {
		m := &v.Matches[k]
		switch m.State {
		case StateCalled, StatePlaying:
			v.Called = append(v.Called, *m)
			bySetup[m.Setup] = m
		case StateQueued:
			v.Queue = append(v.Queue, *m)
		case StateDone:
			v.Recent = append(v.Recent, *m)
		}
	}
	sort.Slice(v.Called, func(a, b int) bool { return v.Called[a].CalledAt.Before(v.Called[b].CalledAt) })
	sort.Slice(v.Recent, func(a, b int) bool { return v.Recent[a].Result.RecordedAt.After(v.Recent[b].Result.RecordedAt) })
	for _, st := range t.Setups {
		v.SetupList = append(v.SetupList, SetupView{Setup: st, Match: bySetup[st.ID]})
	}
	if c := bracket.Champion(ms); c > 0 {
		v.Champion = player(c).Name
	}
	if places := bracket.Placement(ms); places != nil {
		for seed, rank := range places {
			v.Places = append(v.Places, PlaceView{Rank: rank, Name: player(seed).Name})
		}
		sort.Slice(v.Places, func(a, b int) bool {
			if v.Places[a].Rank != v.Places[b].Rank {
				return v.Places[a].Rank < v.Places[b].Rank
			}
			return v.Places[a].Name < v.Places[b].Name
		})
	}
	return v
}

// EntrantByToken は、本人の画面の URL から参加者を探す。
func (v View) EntrantByToken(token string) (Entrant, int, bool) {
	for i, e := range v.Entrants {
		if e.Token == token {
			return e, i + 1, true
		}
	}
	return Entrant{}, 0, false
}

// MatchesOf は、ある人（シード）の試合（行うもの）を番号順に返す。
func (v View) MatchesOf(seed int) []MatchView {
	var out []MatchView
	for _, m := range v.Matches {
		if m.Players[0].Seed == seed || m.Players[1].Seed == seed {
			out = append(out, m)
		}
	}
	return out
}

// Rounds は、トーナメント表を描くため、側（勝者側・敗者側・GF）と回戦ごとに試合（不戦勝を含む）をまとめる。
func (v View) Rounds(side bracket.Side) [][]MatchView {
	maxRound := 0
	for _, m := range v.All {
		if m.Side == side && m.Round > maxRound {
			maxRound = m.Round
		}
	}
	out := make([][]MatchView, maxRound)
	for _, m := range v.All {
		if m.Side == side {
			out[m.Round-1] = append(out[m.Round-1], m)
		}
	}
	return out
}
