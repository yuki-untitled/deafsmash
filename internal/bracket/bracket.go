// Package bracket は、ダブルエリミネーション（2 回負けたら終わり）の組み合わせを作り、結果から進み具合を出す。
//
// 組み合わせは、参加人数とシードだけで決まる「試合の設計図」（Def）として作る。
// 試合の結果（Result）を渡すと、各試合に誰が入るか、どの試合ができる状態かを計算する（Resolve）。
// 結果は Def の番号で持つので、途中の結果を直しても、そこから先を計算し直せる。
package bracket

import (
	"fmt"
	"math/bits"
)

// Side は、勝者側・敗者側・グランドファイナル。
type Side string

const (
	Winners Side = "W"
	Losers  Side = "L"
	Grand   Side = "GF"
)

// SourceKind は、試合の枠に誰が入るか。
type SourceKind int

const (
	FromSeed   SourceKind = iota // シード（何位）の人
	FromWinner                   // ある試合の勝者
	FromLoser                    // ある試合の敗者
)

// Source は、試合の 1 つの枠（どこから人が来るか）。
type Source struct {
	Kind  SourceKind
	Seed  int // FromSeed のとき（1 始まり）
	Match int // FromWinner / FromLoser のとき（Def の添字）
}

// Def は、試合の設計図。
type Def struct {
	Side  Side
	Round int // その側の何回戦か（1 始まり）。GF は 1（1 本目）と 2（やり直し）
	Index int // その回戦の中での位置（0 始まり）
	Slots [2]Source
	// Bye は、参加人数が 2 のべき乗でないために、片方（か両方）が必ず空く試合（実際には行わない）。
	Bye bool
	// Number は、実際に行う試合の番号（1 始まり。呼び出しやカードに使う）。Bye なら 0。
	Number int
	// Depth は、この試合までに必要な試合の段数（番号を付ける順番に使う）。
	Depth int
}

// Label は、画面に出す回戦の名前（例: 勝者側 2 回戦、敗者側 決勝、グランドファイナル）。
func (d Def) Label(defs []Def) string {
	switch d.Side {
	case Grand:
		if d.Round == 2 {
			return "グランドファイナル（2 本目）"
		}
		return "グランドファイナル"
	case Winners:
		last := 0
		for _, o := range defs {
			if o.Side == Winners && o.Round > last {
				last = o.Round
			}
		}
		switch d.Round {
		case last:
			return "勝者側 決勝"
		case last - 1:
			if last >= 3 {
				return "勝者側 準決勝"
			}
		}
		return fmt.Sprintf("勝者側 %d 回戦", d.Round)
	default:
		last := 0
		for _, o := range defs {
			if o.Side == Losers && o.Round > last {
				last = o.Round
			}
		}
		if d.Round == last {
			return "敗者側 決勝"
		}
		return fmt.Sprintf("敗者側 %d 回戦", d.Round)
	}
}

// seedOrder は、size 人の山での、シードの並び（1 位と 2 位が決勝まで当たらない並び）。
func seedOrder(size int) []int {
	order := []int{1, 2}
	for len(order) < size {
		n := len(order) * 2
		next := make([]int, 0, n)
		for _, s := range order {
			next = append(next, s, n+1-s)
		}
		order = next
	}
	return order
}

// Build は、n 人（2 人以上）のダブルエリミネーションの組み合わせを作る。
func Build(n int) ([]Def, error) {
	if n < 2 {
		return nil, fmt.Errorf("参加者が 2 人以上いないと組めません（%d 人）", n)
	}
	size := 1 << bits.Len(uint(n-1)) // n 以上で一番小さい 2 のべき乗
	k := bits.Len(uint(size)) - 1    // 勝者側の回戦の数
	var defs []Def
	add := func(d Def) int {
		defs = append(defs, d)
		return len(defs) - 1
	}

	// 勝者側
	wr := make([][]int, k+1) // wr[回戦] = 試合の添字
	order := seedOrder(size)
	for i := 0; i < size/2; i++ {
		wr[1] = append(wr[1], add(Def{Side: Winners, Round: 1, Index: i, Slots: [2]Source{
			{Kind: FromSeed, Seed: order[2*i]}, {Kind: FromSeed, Seed: order[2*i+1]},
		}}))
	}
	for r := 2; r <= k; r++ {
		prev := wr[r-1]
		for i := 0; i < len(prev)/2; i++ {
			wr[r] = append(wr[r], add(Def{Side: Winners, Round: r, Index: i, Slots: [2]Source{
				{Kind: FromWinner, Match: prev[2*i]}, {Kind: FromWinner, Match: prev[2*i+1]},
			}}))
		}
	}

	// 敗者側: 2*(k-1) 回戦。奇数の回戦は敗者側どうし、偶数の回戦は勝者側から落ちてきた人と当たる。
	// 落ちてくる人の並びは、回戦ごとに逆にする（直前に当たった相手と、すぐまた当たりにくくする）。
	var lbChampion Source
	if k == 1 {
		lbChampion = Source{Kind: FromLoser, Match: wr[1][0]}
	} else {
		var cur []int // 直前の敗者側の回戦の試合
		round := 0
		// 敗者側 1 回戦: 勝者側 1 回戦の負けた人どうし
		round++
		for i := 0; i < len(wr[1])/2; i++ {
			cur = append(cur, add(Def{Side: Losers, Round: round, Index: i, Slots: [2]Source{
				{Kind: FromLoser, Match: wr[1][2*i]}, {Kind: FromLoser, Match: wr[1][2*i+1]},
			}}))
		}
		for r := 2; r <= k; r++ {
			// 勝者側 r 回戦の負けた人が落ちてくる回戦
			round++
			drop := wr[r]
			var next []int
			for i := range cur {
				j := i
				if r%2 == 0 {
					j = len(drop) - 1 - i
				}
				next = append(next, add(Def{Side: Losers, Round: round, Index: i, Slots: [2]Source{
					{Kind: FromWinner, Match: cur[i]}, {Kind: FromLoser, Match: drop[j]},
				}}))
			}
			cur = next
			if r == k {
				break
			}
			// 敗者側どうしで数を半分にする回戦
			round++
			next = nil
			for i := 0; i < len(cur)/2; i++ {
				next = append(next, add(Def{Side: Losers, Round: round, Index: i, Slots: [2]Source{
					{Kind: FromWinner, Match: cur[2*i]}, {Kind: FromWinner, Match: cur[2*i+1]},
				}}))
			}
			cur = next
		}
		lbChampion = Source{Kind: FromWinner, Match: cur[0]}
	}

	// グランドファイナル（勝者側の優勝者が 1 本目で負けたときだけ、2 本目を行う）
	wbChampion := Source{Kind: FromWinner, Match: wr[k][0]}
	gf1 := add(Def{Side: Grand, Round: 1, Slots: [2]Source{wbChampion, lbChampion}})
	add(Def{Side: Grand, Round: 2, Slots: [2]Source{{Kind: FromWinner, Match: gf1}, {Kind: FromLoser, Match: gf1}}})

	markByes(defs, n)
	number(defs)
	return defs, nil
}

// markByes は、シードだけで決まる「空き」を調べ、実際には行わない試合に印を付ける。
func markByes(defs []Def, n int) {
	// empty[i][s] = 試合 i の枠 s が、必ず空く（誰も来ない）か
	type state struct{ empty [2]bool }
	st := make([]state, len(defs))
	// その試合の勝者・敗者が、必ず空くか
	winnerEmpty := make([]bool, len(defs))
	loserEmpty := make([]bool, len(defs))
	for i, d := range defs { // defs は、元の試合が先に来る順に並んでいる
		if d.Side == Grand {
			continue // グランドファイナルに空きは無い（2 人以上いれば、両側に必ず誰かいる）
		}
		for s, src := range d.Slots {
			switch src.Kind {
			case FromSeed:
				st[i].empty[s] = src.Seed > n
			case FromWinner:
				st[i].empty[s] = winnerEmpty[src.Match]
			case FromLoser:
				st[i].empty[s] = loserEmpty[src.Match]
			}
		}
		e := st[i].empty
		if e[0] || e[1] {
			defs[i].Bye = true
			winnerEmpty[i] = e[0] && e[1]
			loserEmpty[i] = true // 不戦勝の試合には、負けた人がいない
		}
	}
}

// number は、実際に行う試合に、行う順の番号を付ける（必要な試合の段数が少ない順。同じなら勝者側 → 敗者側）。
func number(defs []Def) {
	for i, d := range defs {
		depth := 0
		for _, src := range d.Slots {
			if src.Kind != FromSeed {
				dd := defs[src.Match].Depth
				if !defs[src.Match].Bye {
					dd++
				}
				if dd > depth {
					depth = dd
				}
			}
		}
		defs[i].Depth = depth
	}
	idx := make([]int, 0, len(defs))
	for i, d := range defs {
		if !d.Bye {
			idx = append(idx, i)
		}
	}
	sideOrder := map[Side]int{Winners: 0, Losers: 1, Grand: 2}
	// 挿入ソート（試合は多くて数百なので十分）
	for a := 1; a < len(idx); a++ {
		for b := a; b > 0; b-- {
			x, y := defs[idx[b-1]], defs[idx[b]]
			if x.Depth < y.Depth || x.Depth == y.Depth && (sideOrder[x.Side] < sideOrder[y.Side] ||
				sideOrder[x.Side] == sideOrder[y.Side] && (x.Round < y.Round || x.Round == y.Round && x.Index <= y.Index)) {
				break
			}
			idx[b-1], idx[b] = idx[b], idx[b-1]
		}
	}
	for n, i := range idx {
		defs[i].Number = n + 1
	}
}

// Result は、1 試合の結果。Winner は枠の番号（0 か 1）。
type Result struct {
	Winner int
}

// Status は、試合の状態。
type Status string

const (
	Waiting Status = "waiting" // まだ両方の人が決まっていない
	Ready   Status = "ready"   // 両方の人が決まって、行える
	Done    Status = "done"    // 終わった
	Skipped Status = "skipped" // 行わない（不戦勝、要らなくなったグランドファイナル 2 本目）
)

// Match は、計算した試合の状態。Players は、シード（1 始まり）。0 はまだ決まっていない、-1 は空き。
type Match struct {
	Def
	Players [2]int
	Status  Status
	Winner  int // 勝った人のシード（終わったとき）
	Loser   int // 負けた人のシード（終わったとき。いなければ -1）
}

const empty = -1

// Resolve は、結果から各試合の状態を計算する。results のキーは Def の添字。
// 行えない試合（両方が決まっていない・行わない試合）の結果は無視する。
func Resolve(defs []Def, n int, results map[int]Result) []Match {
	ms := make([]Match, len(defs))
	for i, d := range defs {
		m := Match{Def: d}
		for s, src := range d.Slots {
			switch src.Kind {
			case FromSeed:
				if src.Seed > n {
					m.Players[s] = empty
				} else {
					m.Players[s] = src.Seed
				}
			case FromWinner:
				m.Players[s] = outcome(ms[src.Match], true)
			case FromLoser:
				m.Players[s] = outcome(ms[src.Match], false)
			}
		}
		p := m.Players
		switch {
		case d.Side == Grand && d.Round == 2:
			// 1 本目で、勝者側の優勝者（枠 0）が勝ったら行わない
			gf1 := ms[d.Slots[0].Match]
			switch {
			case gf1.Status != Done:
				m.Status = Waiting
				m.Players = [2]int{0, 0}
			case gf1.Winner == gf1.Players[0]:
				m.Status = Skipped
				m.Players = [2]int{0, 0}
			default:
				m.Status = Ready
				// やり直しの試合は、1 本目と同じ並び（勝者側の優勝者を枠 0）にする
				m.Players = gf1.Players
			}
		case p[0] == 0 || p[1] == 0:
			m.Status = Waiting
		case p[0] == empty && p[1] == empty:
			m.Status = Skipped
			m.Winner, m.Loser = empty, empty
		case p[0] == empty || p[1] == empty:
			m.Status = Skipped
			if p[0] == empty {
				m.Winner = p[1]
			} else {
				m.Winner = p[0]
			}
			m.Loser = empty
		default:
			m.Status = Ready
		}
		if m.Status == Ready {
			if r, ok := results[i]; ok && (r.Winner == 0 || r.Winner == 1) {
				m.Status = Done
				m.Winner = m.Players[r.Winner]
				m.Loser = m.Players[1-r.Winner]
			}
		}
		ms[i] = m
	}
	return ms
}

// outcome は、試合の勝者（winner=true）か敗者の、シード。まだ決まっていなければ 0、空きなら -1。
func outcome(m Match, winner bool) int {
	switch m.Status {
	case Done, Skipped:
		if winner {
			return m.Winner
		}
		return m.Loser
	}
	return 0
}

// Champion は、優勝者のシード（まだ決まっていなければ 0）。
func Champion(ms []Match) int {
	gf1, gf2 := ms[len(ms)-2], ms[len(ms)-1]
	switch {
	case gf2.Status == Done:
		return gf2.Winner
	case gf1.Status == Done && gf2.Status == Skipped:
		return gf1.Winner
	}
	return 0
}

// Placement は、大会が終わったときの各シードの順位（優勝 1、準優勝 2、…）。終わっていなければ nil。
// ダブルエリミの慣例どおり、敗者側の同じ回戦で敗退した人は同じ順位（例: 5 位タイ）にする。
// 不戦勝で上がった枠は数えない。
func Placement(ms []Match) map[int]int {
	c := Champion(ms)
	if c <= 0 {
		return nil
	}
	place := map[int]int{c: 1}
	gf1, gf2 := ms[len(ms)-2], ms[len(ms)-1]
	if gf2.Status == Done {
		place[gf2.Loser] = 2
	} else {
		place[gf1.Loser] = 2
	}
	better := 2
	maxRound := 0
	for _, m := range ms {
		if m.Side == Losers && m.Round > maxRound {
			maxRound = m.Round
		}
	}
	for r := maxRound; r >= 1; r-- {
		var out []int
		for _, m := range ms {
			if m.Side == Losers && m.Round == r && m.Status == Done {
				out = append(out, m.Loser)
			}
		}
		for _, s := range out {
			place[s] = better + 1
		}
		better += len(out)
	}
	return place
}
