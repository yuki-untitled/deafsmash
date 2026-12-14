package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T, n int) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.json"))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2027, 2, 20, 13, 0, 0, 0, time.Local)
	s.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	for i := 0; i < n; i++ {
		if _, err := s.AddEntrant(string(rune('A'+i)), "", false); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func win(winner int) MatchResult {
	r := MatchResult{Winner: winner}
	r.Score[winner] = 2
	return r
}

func TestEntry(t *testing.T) {
	s := newStore(t, 0)
	if _, err := s.AddEntrant("  たろう  ", "マリオ", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddEntrant("たろう", "", false); err == nil || !strings.Contains(err.Error(), "もうエントリー") {
		t.Errorf("同じ名前は断るはず: %v", err)
	}
	if _, err := s.AddEntrant(" ", "", false); err == nil {
		t.Error("空の名前は断るはず")
	}
	if _, err := s.AddEntrant(strings.Repeat("あ", 21), "", false); err == nil {
		t.Error("長すぎる名前は断るはず")
	}
	s.SetEntryOpen(false)
	if _, err := s.AddEntrant("はなこ", "", false); err == nil {
		t.Error("締め切ったら断るはず")
	}
	if _, err := s.AddEntrant("はなこ", "", true); err != nil {
		t.Errorf("運営は締め切ったあとでも足せるはず: %v", err)
	}
	v := s.View()
	if len(v.Entrants) != 2 || v.Entrants[0].Name != "たろう" || len(v.Entrants[0].Token) != 32 {
		t.Errorf("エントリー: %+v", v.Entrants)
	}
}

func TestRunTournament(t *testing.T) {
	s := newStore(t, 6)
	s.SetSetupCount(2)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	v := s.View()
	// 6 人: 1 回戦で行う試合は #1・#2 の 2 つ。台は 2 つなので両方呼ばれる
	if len(v.Called) != 2 || v.Called[0].Number != 1 || v.Called[0].Setup != 1 || v.Called[1].Setup != 2 {
		t.Fatalf("呼び出し: %+v", v.Called)
	}
	if _, err := s.AddEntrant("Z", "", true); err == nil {
		t.Error("始まったあとはエントリーできないはず")
	}
	// 始まる前の結果は、呼び出し中でも入れられる（カードを渡し忘れても困らない）
	s.StartMatch(1)
	if v := s.View(); v.Called[0].State != StatePlaying {
		t.Errorf("対戦中になるはず: %+v", v.Called[0])
	}
	if err := s.RecordResult(1, win(0)); err != nil {
		t.Fatal(err)
	}
	v = s.View()
	// 台 1 が空き、次の試合が呼ばれる
	if v.SetupList[0].Match == nil || v.SetupList[0].Match.Number == 1 {
		t.Errorf("台 1 に次の試合が入るはず: %+v", v.SetupList[0].Match)
	}
	// 最後まで進める
	for step := 0; step < 30 && s.View().Phase != PhaseFinished; step++ {
		v := s.View()
		if len(v.Called) == 0 {
			t.Fatalf("呼び出しが無いのに終わっていない: %+v", v.Queue)
		}
		if err := s.RecordResult(v.Called[0].Number, win(step%2)); err != nil {
			t.Fatal(err)
		}
	}
	v = s.View()
	if v.Phase != PhaseFinished || v.Champion == "" || len(v.Places) != 6 {
		t.Fatalf("終わるはず: phase=%s champion=%q places=%v", v.Phase, v.Champion, v.Places)
	}
	if len(v.Called) != 0 {
		t.Errorf("終わったら呼び出しは無いはず: %+v", v.Called)
	}
}

func TestResultValidation(t *testing.T) {
	s := newStore(t, 4)
	s.Start()
	if err := s.RecordResult(1, MatchResult{Winner: 0, Score: [2]int{1, 0}}); err == nil {
		t.Error("BO3 で 1-0 は断るはず")
	}
	if err := s.RecordResult(1, MatchResult{Winner: 0, Score: [2]int{2, 2}}); err == nil {
		t.Error("2-2 は断るはず")
	}
	// 1 戦ずつの記録から数える
	r := MatchResult{Winner: 1, Games: []Game{{Stage: "終点", Winner: 1}, {Stage: "戦場", Winner: 0}, {Stage: "小戦場", Winner: 1}}}
	if err := s.RecordResult(1, r); err != nil {
		t.Fatal(err)
	}
	v := s.View()
	if m := v.Matches[0]; m.Result.Score != [2]int{1, 2} || m.Winner != 1 {
		t.Errorf("1-2 で枠 1 の勝ちのはず: %+v", m.Result)
	}
	if err := s.RecordResult(1, MatchResult{Winner: 0, Forfeit: true}); err != nil {
		t.Errorf("不戦勝は本数が無くてよいはず: %v", err)
	}
	if err := s.RecordResult(99, win(0)); err == nil {
		t.Error("無い試合は断るはず")
	}
}

func TestCorrection(t *testing.T) {
	s := newStore(t, 4)
	s.SetSetupCount(4)
	s.Start()
	s.RecordResult(1, win(0))
	s.RecordResult(2, win(0))
	v := s.View()
	var final MatchView
	for _, m := range v.Called {
		if m.Label == "勝者側 決勝" {
			final = m
		}
	}
	if final.Number == 0 {
		t.Fatalf("勝者側 決勝が呼ばれるはず: %+v", v.Called)
	}
	// 決勝が呼び出し中（まだ始まっていない）なら、#1 を直せる。直すと呼び直される
	if err := s.RecordResult(1, win(1)); err != nil {
		t.Fatalf("直せるはず: %v", err)
	}
	// 決勝が始まったら、#1 は直せない
	s.StartMatch(final.Number)
	if err := s.RecordResult(1, win(0)); err == nil || !strings.Contains(err.Error(), "始まっている") {
		t.Errorf("直せないはず: %v", err)
	}
	if err := s.ClearResult(1); err == nil {
		t.Error("取り消せないはず")
	}
	// 決勝の結果を取り消せば、また直せる
	s.RecordResult(final.Number, win(0))
	if err := s.ClearResult(final.Number); err != nil {
		t.Fatal(err)
	}
}

func TestSetups(t *testing.T) {
	s := newStore(t, 8)
	s.SetSetupCount(3)
	s.Start()
	v := s.View()
	if len(v.Called) != 3 {
		t.Fatalf("3 台に呼び出し: %+v", v.Called)
	}
	// 台 2 を使えなくすると、そこの試合（まだ始まっていない）は外れ、ほかに空きが無いので待ちに戻る
	if err := s.SetSetup(2, false, "コントローラー不調"); err != nil {
		t.Fatal(err)
	}
	v = s.View()
	if len(v.Called) != 2 || v.SetupList[1].Match != nil || v.SetupList[1].Note != "コントローラー不調" {
		t.Fatalf("台 2 は空くはず: %+v", v.SetupList[1])
	}
	// 対戦中の台は使えなくできない
	s.StartMatch(v.SetupList[0].Match.Number)
	if err := s.SetSetup(1, false, ""); err == nil {
		t.Error("対戦中の台は使えなくできないはず")
	}
	// 戻すと、また呼ばれる
	s.SetSetup(2, true, "")
	if v := s.View(); v.SetupList[1].Match == nil {
		t.Error("台 2 に戻ったら呼ばれるはず")
	}
	// 呼び出し中の試合を、空いている台に移す（8 人の 1 回戦は 4 試合なので、5 台目は空く）
	s.SetSetupCount(5)
	v = s.View()
	if v.SetupList[4].Match != nil {
		t.Fatalf("5 台目は空いているはず: %+v", v.SetupList[4].Match)
	}
	m := v.SetupList[2].Match.Number
	if err := s.MoveMatch(m, 5); err != nil {
		t.Fatal(err)
	}
	if v := s.View(); v.SetupList[4].Match == nil || v.SetupList[4].Match.Number != m || v.SetupList[2].Match != nil {
		t.Errorf("第 5 台に移るはず: %+v", v.SetupList[4].Match)
	}
	if err := s.MoveMatch(v.SetupList[0].Match.Number, 5); err == nil {
		t.Error("使っている台には移せないはず")
	}
}

func TestPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.json")
	s, _ := Open(path)
	s.AddEntrant("A", "", false)
	s.AddEntrant("B", "", false)
	s.Start()
	s.RecordResult(1, win(1))
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	v := s2.View()
	if v.Phase != PhaseRunning || len(v.Recent) != 1 || v.Recent[0].Winner != 1 {
		t.Fatalf("読み直しても同じはず: %+v", v.Recent)
	}
}
