package bracket

import (
	"math/rand"
	"sort"
	"testing"
)

func TestSeedOrder(t *testing.T) {
	got := seedOrder(8)
	want := []int{1, 8, 4, 5, 2, 7, 3, 6}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("seedOrder(8) = %v, want %v", got, want)
		}
	}
}

// play は、行える試合を、決まった順（番号の小さい順）にランダムな結果で進め、最後まで行う。
func play(t *testing.T, n int, rng *rand.Rand) ([]Def, []Match, map[int]Result) {
	t.Helper()
	defs, err := Build(n)
	if err != nil {
		t.Fatal(err)
	}
	results := map[int]Result{}
	for step := 0; step < 10*n+10; step++ {
		ms := Resolve(defs, n, results)
		// 同じ人が、同時に 2 つの試合に入っていないか
		busy := map[int]int{}
		var ready []int
		for i, m := range ms {
			if m.Status != Ready {
				continue
			}
			for _, p := range m.Players {
				if p <= 0 {
					t.Fatalf("n=%d: 行える試合に、決まっていない枠がある: %+v", n, m)
				}
				if prev, ok := busy[p]; ok {
					t.Fatalf("n=%d: シード %d が、#%d と #%d に同時に入っている", n, p, ms[prev].Number, m.Number)
				}
				busy[p] = i
			}
			ready = append(ready, i)
		}
		if len(ready) == 0 {
			return defs, ms, results
		}
		sort.Slice(ready, func(a, b int) bool { return ms[ready[a]].Number < ms[ready[b]].Number })
		results[ready[0]] = Result{Winner: rng.Intn(2)}
	}
	t.Fatalf("n=%d: 終わらない", n)
	return nil, nil, nil
}

func TestFullTournaments(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for n := 2; n <= 40; n++ {
		for trial := 0; trial < 20; trial++ {
			defs, ms, _ := play(t, n, rng)

			champ := Champion(ms)
			if champ <= 0 || champ > n {
				t.Fatalf("n=%d: 優勝者が決まらない", n)
			}
			// 負けた回数: 優勝者は 0 か 1（GF の 1 本目で負けたとき）、ほかは全員ちょうど 2
			losses := map[int]int{}
			played := 0
			for _, m := range ms {
				if m.Status == Done {
					played++
					losses[m.Loser]++
				}
				if m.Status == Ready || m.Status == Waiting {
					t.Fatalf("n=%d: 終わったのに残っている試合: %+v", n, m)
				}
			}
			for s := 1; s <= n; s++ {
				want := 2
				if s == champ {
					if losses[s] > 1 {
						t.Fatalf("n=%d: 優勝者が %d 回負けている", n, losses[s])
					}
					continue
				}
				if losses[s] != want {
					t.Fatalf("n=%d: シード %d の負けが %d 回", n, s, losses[s])
				}
			}
			// 試合の数は 2n-2（やり直し無し）か 2n-1（やり直しあり）
			if played != 2*n-2 && played != 2*n-1 {
				t.Fatalf("n=%d: 行った試合が %d", n, played)
			}
			// 順位: 全員に付き、優勝 1・準優勝 2 は 1 人ずつ
			place := Placement(ms)
			if len(place) != n || place[champ] != 1 {
				t.Fatalf("n=%d: 順位が全員に付いていない: %v", n, place)
			}
			count := map[int]int{}
			for _, r := range place {
				count[r]++
			}
			if count[1] != 1 || count[2] != 1 {
				t.Fatalf("n=%d: 1 位・2 位が 1 人ずつでない: %v", n, count)
			}
			checkNumbers(t, n, defs)
		}
	}
}

// 番号は 1 から連番で、元の試合より後の番号になっている（番号順に呼べば、待たされない）
func checkNumbers(t *testing.T, n int, defs []Def) {
	t.Helper()
	seen := map[int]bool{}
	real := 0
	for _, d := range defs {
		if d.Bye {
			if d.Number != 0 {
				t.Fatalf("n=%d: 不戦勝の試合に番号がある", n)
			}
			continue
		}
		real++
		if d.Number <= 0 || seen[d.Number] {
			t.Fatalf("n=%d: 番号が重なるか 0: %d", n, d.Number)
		}
		seen[d.Number] = true
		for _, src := range d.Slots {
			if src.Kind != FromSeed && !defs[src.Match].Bye && defs[src.Match].Number >= d.Number {
				t.Fatalf("n=%d: #%d が、元の試合 #%d より前の番号", n, d.Number, defs[src.Match].Number)
			}
		}
	}
	for i := 1; i <= real; i++ {
		if !seen[i] {
			t.Fatalf("n=%d: 番号 %d が抜けている", n, i)
		}
	}
}

func TestByes(t *testing.T) {
	// 6 人: 8 人の山で、シード 1・2 は 1 回戦が不戦勝
	defs, _ := Build(6)
	ms := Resolve(defs, 6, nil)
	byes := 0
	for _, m := range ms {
		if m.Side == Winners && m.Round == 1 {
			if m.Status == Skipped {
				byes++
				if m.Winner != 1 && m.Winner != 2 {
					t.Errorf("不戦勝はシード 1・2 のはず: %+v", m)
				}
			}
		}
	}
	if byes != 2 {
		t.Errorf("勝者側 1 回戦の不戦勝は 2 つのはず: %d", byes)
	}
	// 1 回戦で行う試合は 2 つ（3 位 vs 6 位、4 位 vs 5 位）、番号は #1・#2
	for _, m := range ms {
		if m.Side == Winners && m.Round == 1 && m.Status == Ready && m.Number > 2 {
			t.Errorf("1 回戦の番号が #1・#2 でない: %+v", m)
		}
	}
}

func TestGrandFinalReset(t *testing.T) {
	defs, _ := Build(2)
	// 2 人: 勝者側 決勝（#1）→ GF（#2）→ 必要ならやり直し（#3）
	gf1, gf2 := len(defs)-2, len(defs)-1
	wf := 0
	r := map[int]Result{wf: {Winner: 0}} // シード 1 が勝者側で勝つ
	ms := Resolve(defs, 2, r)
	if ms[gf1].Status != Ready || ms[gf1].Players != [2]int{1, 2} {
		t.Fatalf("GF の組み合わせ: %+v", ms[gf1])
	}
	r[gf1] = Result{Winner: 1} // 敗者側から来たシード 2 が勝つ → やり直し
	ms = Resolve(defs, 2, r)
	if ms[gf2].Status != Ready || Champion(ms) != 0 {
		t.Fatalf("やり直しがあるはず: %+v", ms[gf2])
	}
	r[gf2] = Result{Winner: 1}
	ms = Resolve(defs, 2, r)
	if Champion(ms) != 2 {
		t.Fatalf("優勝はシード 2: %d", Champion(ms))
	}
	// 勝者側の優勝者が GF の 1 本目で勝てば、やり直しは無い
	r = map[int]Result{wf: {Winner: 0}, gf1: {Winner: 0}}
	ms = Resolve(defs, 2, r)
	if ms[gf2].Status != Skipped || Champion(ms) != 1 {
		t.Fatalf("やり直しは無いはず: %+v", ms[gf2])
	}
}

func TestResultsForNotReadyMatchesAreIgnored(t *testing.T) {
	defs, _ := Build(4)
	// 勝者側 決勝の結果だけがあっても、元の試合が終わっていなければ無視
	final := -1
	for i, d := range defs {
		if d.Side == Winners && d.Round == 2 {
			final = i
		}
	}
	ms := Resolve(defs, 4, map[int]Result{final: {Winner: 0}})
	if ms[final].Status != Waiting {
		t.Fatalf("元の試合が終わる前は waiting のはず: %+v", ms[final])
	}
}

func TestLabels(t *testing.T) {
	defs, _ := Build(8)
	got := map[string]bool{}
	for _, d := range defs {
		got[d.Label(defs)] = true
	}
	for _, want := range []string{"勝者側 1 回戦", "勝者側 準決勝", "勝者側 決勝", "敗者側 1 回戦", "敗者側 決勝", "グランドファイナル", "グランドファイナル（2 本目）"} {
		if !got[want] {
			t.Errorf("ラベル %q が無い: %v", want, got)
		}
	}
}
