// Package store は、大会の状態を持ち、ファイル（JSON）に保存する。
// 操作はすべて Store のメソッドで行い、変わるたびに保存して、見ている画面に知らせる。
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yuki-untitled/deafsmash/internal/bracket"
)

// Phase は、大会の段階。
type Phase string

const (
	PhaseEntry    Phase = "entry"    // エントリー受付中（組み合わせ前）
	PhaseRunning  Phase = "running"  // 大会中
	PhaseFinished Phase = "finished" // 終わった
)

type Entrant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Character string    `json:"character,omitempty"`
	Token     string    `json:"token"` // 本人の画面の URL に使う（推測できない値）
	CreatedAt time.Time `json:"created_at"`
}

// Game は、1 戦の記録（対戦カードに書いてもらう内容）。Winner は枠の番号（0 か 1）。
type Game struct {
	Stage     string    `json:"stage,omitempty"`
	Character [2]string `json:"character"`
	Winner    int       `json:"winner"`
}

// MatchResult は、1 試合の結果。
type MatchResult struct {
	Winner     int       `json:"winner"` // 枠の番号（0 か 1）
	Score      [2]int    `json:"score"`
	Games      []Game    `json:"games,omitempty"`
	Forfeit    bool      `json:"forfeit,omitempty"` // 不戦勝（来なかった・棄権）
	RecordedAt time.Time `json:"recorded_at"`
}

type Setup struct {
	ID      int    `json:"id"` // 台の番号（1 始まり）
	Enabled bool   `json:"enabled"`
	Note    string `json:"note,omitempty"` // 台のメモ・使えない理由
}

// Assignment は、試合の台への割り当て（呼び出し）。
type Assignment struct {
	Setup     int       `json:"setup"`
	CalledAt  time.Time `json:"called_at"`
	StartedAt time.Time `json:"started_at,omitempty"` // 対戦カードを渡して、始まったとき
}

// Info は、トップに出す大会の案内（運営が書く）。
type Info struct {
	Lead    string `json:"lead,omitempty"`    // ひとことの紹介（トップの大会名の下に出す）
	Date    string `json:"date,omitempty"`    // 日時（自由に書く。例: 2027年2月20日（土）13:00〜）
	Place   string `json:"place,omitempty"`   // 場所
	Rules   string `json:"rules,omitempty"`   // ルール（改行あり）
	Contact string `json:"contact,omitempty"` // 連絡先（Discord のサーバーなど）
}

// Tournament は、保存する大会の状態。
type Tournament struct {
	Name         string              `json:"name"`
	BestOf       int                 `json:"best_of"`
	Phase        Phase               `json:"phase"`
	EntryOpen    bool                `json:"entry_open"`
	Entrants     []Entrant           `json:"entrants"` // 大会を始めたあとは、シード順（1 位が先頭）
	Defs         []bracket.Def       `json:"defs,omitempty"`
	Results      map[int]MatchResult `json:"results,omitempty"` // キーは Defs の添字
	Setups       []Setup             `json:"setups"`
	Assignments  map[int]Assignment  `json:"assignments,omitempty"` // キーは Defs の添字
	Announcement string              `json:"announcement,omitempty"`
	Info         Info                `json:"info"`
	Version      int64               `json:"version"`
}

func newTournament() Tournament {
	return Tournament{Name: "Deaf Smash", BestOf: 3, Phase: PhaseEntry, EntryOpen: true,
		Results: map[int]MatchResult{}, Assignments: map[int]Assignment{},
		Setups: []Setup{{ID: 1, Enabled: true}, {ID: 2, Enabled: true}, {ID: 3, Enabled: true}, {ID: 4, Enabled: true}}}
}

// Store は、大会の状態を持つ。
type Store struct {
	path string
	now  func() time.Time

	mu   sync.Mutex
	t    Tournament
	subs map[chan struct{}]struct{}
}

// Open は、path の大会を読む。無ければ新しい大会を作る。path が空ならファイルに保存しない。
func Open(path string) (*Store, error) {
	s := &Store{path: path, now: time.Now, t: newTournament(), subs: map[chan struct{}]struct{}{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.t); err != nil {
		return nil, fmt.Errorf("大会のファイルを読めません（%s）: %w", path, err)
	}
	s.t.normalize()
	return s, nil
}

// Subscribe は、変わったときに知らせる channel を返す。unsubscribe で止める。
func (s *Store) Subscribe() (ch chan struct{}, unsubscribe func()) {
	ch = make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// update は、fn で状態を変え、成功したら保存して知らせる。失敗したら元に戻す。
func (s *Store) update(fn func(t *Tournament) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, err := clone(s.t)
	if err != nil {
		return err
	}
	if err := fn(&s.t); err != nil {
		s.t = backup
		return err
	}
	s.t.Version++
	if err := s.save(); err != nil {
		s.t = backup
		return fmt.Errorf("保存できません: %w", err)
	}
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

func clone(t Tournament) (Tournament, error) {
	data, err := json.Marshal(t)
	if err != nil {
		return t, err
	}
	var c Tournament
	err = json.Unmarshal(data, &c)
	c.normalize()
	return c, err
}

// normalize は、JSON から戻したときに nil になる空のマップを作り直す。
func (t *Tournament) normalize() {
	if t.Results == nil {
		t.Results = map[int]MatchResult{}
	}
	if t.Assignments == nil {
		t.Assignments = map[int]Assignment{}
	}
}

func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.t, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".tournament-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// --- エントリー ---------------------------------------------------------

const MaxNameLen = 20

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", errors.New("名前を入れてください")
	}
	if utf8.RuneCountInString(name) > MaxNameLen {
		return "", fmt.Errorf("名前は %d 文字までにしてください", MaxNameLen)
	}
	return name, nil
}

// AddEntrant は、エントリーする。staff が true なら、受付を締めたあとでも足せる。
func (s *Store) AddEntrant(name, character string, staff bool) (Entrant, error) {
	var e Entrant
	err := s.update(func(t *Tournament) error {
		if t.Phase != PhaseEntry {
			return errors.New("大会が始まったので、エントリーは締め切りました")
		}
		if !t.EntryOpen && !staff {
			return errors.New("エントリーの受付は締め切りました。運営に声をかけてください")
		}
		n, err := cleanName(name)
		if err != nil {
			return err
		}
		for _, o := range t.Entrants {
			if o.Name == n {
				return fmt.Errorf("「%s」はもうエントリーしています。別の名前にするか、運営に声をかけてください", n)
			}
		}
		c := strings.TrimSpace(character)
		if utf8.RuneCountInString(c) > 30 {
			return errors.New("キャラは 30 文字までにしてください")
		}
		e = Entrant{ID: randomToken(6), Name: n, Character: c, Token: randomToken(16), CreatedAt: s.now()}
		t.Entrants = append(t.Entrants, e)
		return nil
	})
	return e, err
}

func (s *Store) RemoveEntrant(id string) error {
	return s.update(func(t *Tournament) error {
		if t.Phase != PhaseEntry {
			return errors.New("大会が始まったあとは、エントリーを消せません（棄権は試合の不戦敗で扱います）")
		}
		for i, e := range t.Entrants {
			if e.ID == id {
				t.Entrants = append(t.Entrants[:i], t.Entrants[i+1:]...)
				return nil
			}
		}
		return errors.New("その参加者は見つかりません")
	})
}

// MoveEntrant は、シードの順を 1 つ上（delta=-1）か下（+1）に動かす。
func (s *Store) MoveEntrant(id string, delta int) error {
	return s.update(func(t *Tournament) error {
		if t.Phase != PhaseEntry {
			return errors.New("大会が始まったあとは、シードを変えられません")
		}
		for i, e := range t.Entrants {
			if e.ID == id {
				j := i + delta
				if j < 0 || j >= len(t.Entrants) {
					return nil
				}
				t.Entrants[i], t.Entrants[j] = t.Entrants[j], t.Entrants[i]
				return nil
			}
		}
		return errors.New("その参加者は見つかりません")
	})
}

// Shuffle は、シードの順をランダムにする。
func (s *Store) Shuffle() error {
	return s.update(func(t *Tournament) error {
		if t.Phase != PhaseEntry {
			return errors.New("大会が始まったあとは、シードを変えられません")
		}
		for i := len(t.Entrants) - 1; i > 0; i-- {
			j, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
			k := int(j.Int64())
			t.Entrants[i], t.Entrants[k] = t.Entrants[k], t.Entrants[i]
		}
		return nil
	})
}

func (s *Store) SetEntryOpen(open bool) error {
	return s.update(func(t *Tournament) error { t.EntryOpen = open; return nil })
}

func (s *Store) SetSettings(name string, bestOf int) error {
	return s.update(func(t *Tournament) error {
		name = strings.TrimSpace(name)
		if name == "" || utf8.RuneCountInString(name) > 40 {
			return errors.New("大会名は 1〜40 文字にしてください")
		}
		if bestOf != 1 && bestOf != 3 && bestOf != 5 {
			return errors.New("何本先取かは、BO1・BO3・BO5 から選んでください")
		}
		t.Name, t.BestOf = name, bestOf
		return nil
	})
}

// --- 大会の進行 ---------------------------------------------------------

// Start は、今のシード順で組み合わせを作り、大会を始める。
func (s *Store) Start() error {
	return s.update(func(t *Tournament) error {
		if t.Phase != PhaseEntry {
			return errors.New("大会はもう始まっています")
		}
		defs, err := bracket.Build(len(t.Entrants))
		if err != nil {
			return err
		}
		t.Defs = defs
		t.Results = map[int]MatchResult{}
		t.Assignments = map[int]Assignment{}
		t.Phase = PhaseRunning
		t.EntryOpen = false
		s.autoAssign(t)
		return nil
	})
}

// Reset は、大会を組み合わせ前に戻す（エントリーと台はそのまま）。結果はすべて消える。
func (s *Store) Reset() error {
	return s.update(func(t *Tournament) error {
		t.Phase = PhaseEntry
		t.Defs = nil
		t.Results, t.Assignments = map[int]MatchResult{}, map[int]Assignment{}
		return nil
	})
}

func resolve(t *Tournament) []bracket.Match {
	results := map[int]bracket.Result{}
	for i, r := range t.Results {
		results[i] = bracket.Result{Winner: r.Winner}
	}
	return bracket.Resolve(t.Defs, len(t.Entrants), results)
}

func (t *Tournament) defByNumber(number int) (int, error) {
	for i, d := range t.Defs {
		if d.Number == number && !d.Bye {
			return i, nil
		}
	}
	return 0, fmt.Errorf("#%d の試合はありません", number)
}

// RecordResult は、試合の結果を記録する。終わった試合の結果も、その先の試合がまだ始まっていなければ直せる。
func (s *Store) RecordResult(number int, r MatchResult) error {
	return s.update(func(t *Tournament) error {
		if t.Phase == PhaseEntry {
			return errors.New("大会はまだ始まっていません")
		}
		i, err := t.defByNumber(number)
		if err != nil {
			return err
		}
		ms := resolve(t)
		switch ms[i].Status {
		case bracket.Ready:
		case bracket.Done:
			if err := t.checkDownstreamUntouched(i); err != nil {
				return err
			}
		default:
			return fmt.Errorf("#%d は、まだ対戦する 2 人が決まっていません", number)
		}
		if err := validateResult(&r, t.BestOf); err != nil {
			return err
		}
		r.RecordedAt = s.now()
		t.Results[i] = r
		delete(t.Assignments, i)
		s.finishIfDone(t)
		s.autoAssign(t)
		return nil
	})
}

// ClearResult は、結果を取り消す（その先の試合がまだ始まっていなければ）。
func (s *Store) ClearResult(number int) error {
	return s.update(func(t *Tournament) error {
		i, err := t.defByNumber(number)
		if err != nil {
			return err
		}
		if _, ok := t.Results[i]; !ok {
			return fmt.Errorf("#%d には結果がありません", number)
		}
		if err := t.checkDownstreamUntouched(i); err != nil {
			return err
		}
		delete(t.Results, i)
		if t.Phase == PhaseFinished {
			t.Phase = PhaseRunning
		}
		s.autoAssign(t)
		return nil
	})
}

// checkDownstreamUntouched は、試合 i の結果を使う試合が、まだ呼ばれても終わってもいないことを確かめる。
// 呼び出しだけされている試合は、呼び出しを取り消してから直す。
func (t *Tournament) checkDownstreamUntouched(i int) error {
	for j, d := range t.Defs {
		for _, src := range d.Slots {
			if src.Kind == bracket.FromSeed || src.Match != i {
				continue
			}
			if _, done := t.Results[j]; done {
				return fmt.Errorf("この結果を使う #%d がもう終わっているので、直せません。先に #%d の結果を取り消してください", d.Number, d.Number)
			}
			if a, ok := t.Assignments[j]; ok {
				if !a.StartedAt.IsZero() {
					return fmt.Errorf("この結果を使う #%d がもう始まっているので、直せません", d.Number)
				}
				delete(t.Assignments, j) // 呼び出しだけなら取り消す（直したあとで呼び直す）
			}
		}
	}
	return nil
}

func validateResult(r *MatchResult, bestOf int) error {
	if r.Winner != 0 && r.Winner != 1 {
		return errors.New("勝った人を選んでください")
	}
	if r.Forfeit {
		r.Games = nil
		r.Score = [2]int{}
		return nil
	}
	if len(r.Games) > 0 {
		// 1 戦ずつの記録から、取った本数を数える
		r.Score = [2]int{}
		for _, g := range r.Games {
			if g.Winner != 0 && g.Winner != 1 {
				return errors.New("各戦の勝ちを選んでください")
			}
			r.Score[g.Winner]++
		}
	}
	need := bestOf/2 + 1
	if r.Score[r.Winner] != need || r.Score[1-r.Winner] >= need {
		return fmt.Errorf("BO%d では、勝った人がちょうど %d 本取っている必要があります（今は %d-%d）", bestOf, need, r.Score[0], r.Score[1])
	}
	return nil
}

func (s *Store) finishIfDone(t *Tournament) {
	if bracket.Champion(resolve(t)) > 0 {
		t.Phase = PhaseFinished
		t.Assignments = map[int]Assignment{}
	}
}

// autoAssign は、空いている台に、行える試合を番号の小さい順に割り当てる（呼び出す）。
func (s *Store) autoAssign(t *Tournament) {
	if t.Phase != PhaseRunning {
		return
	}
	ms := resolve(t)
	busySetup := map[int]bool{}
	for i, a := range t.Assignments {
		if ms[i].Status != bracket.Ready {
			delete(t.Assignments, i) // 結果を直したなどで、もう行えない試合の呼び出しは外す
			continue
		}
		busySetup[a.Setup] = true
	}
	var queue []int
	for i, m := range ms {
		if m.Status == bracket.Ready {
			if _, assigned := t.Assignments[i]; !assigned {
				queue = append(queue, i)
			}
		}
	}
	sort.Slice(queue, func(a, b int) bool { return ms[queue[a]].Number < ms[queue[b]].Number })
	for _, st := range t.Setups {
		if !st.Enabled || busySetup[st.ID] || len(queue) == 0 {
			continue
		}
		t.Assignments[queue[0]] = Assignment{Setup: st.ID, CalledAt: s.now()}
		queue = queue[1:]
	}
}

// StartMatch は、呼び出した試合が始まった（対戦カードを渡した）ことを記録する。
func (s *Store) StartMatch(number int) error {
	return s.update(func(t *Tournament) error {
		i, err := t.defByNumber(number)
		if err != nil {
			return err
		}
		a, ok := t.Assignments[i]
		if !ok {
			return fmt.Errorf("#%d は呼び出されていません", number)
		}
		if a.StartedAt.IsZero() {
			a.StartedAt = s.now()
			t.Assignments[i] = a
		}
		return nil
	})
}

// Recall は、呼び出しをやり直す（呼んだ時刻を今にする。来ない人をもう一度呼ぶとき）。
func (s *Store) Recall(number int) error {
	return s.update(func(t *Tournament) error {
		i, err := t.defByNumber(number)
		if err != nil {
			return err
		}
		a, ok := t.Assignments[i]
		if !ok {
			return fmt.Errorf("#%d は呼び出されていません", number)
		}
		a.CalledAt, a.StartedAt = s.now(), time.Time{}
		t.Assignments[i] = a
		return nil
	})
}

// MoveMatch は、呼び出した試合を、別の空いている台に移す。
func (s *Store) MoveMatch(number, setup int) error {
	return s.update(func(t *Tournament) error {
		i, err := t.defByNumber(number)
		if err != nil {
			return err
		}
		a, ok := t.Assignments[i]
		if !ok {
			return fmt.Errorf("#%d は呼び出されていません", number)
		}
		found := false
		for _, st := range t.Setups {
			if st.ID == setup {
				found = st.Enabled
			}
		}
		if !found {
			return fmt.Errorf("第 %d 台は使えません", setup)
		}
		for j, o := range t.Assignments {
			if j != i && o.Setup == setup {
				return fmt.Errorf("第 %d 台は、#%d が使っています", setup, t.Defs[j].Number)
			}
		}
		a.Setup = setup
		t.Assignments[i] = a
		return nil
	})
}

// --- 台 -----------------------------------------------------------------

// SetSetupCount は、台の数を決める（減らすときは、使っていない台だけ）。
func (s *Store) SetSetupCount(n int) error {
	return s.update(func(t *Tournament) error {
		if n < 1 || n > 50 {
			return errors.New("台の数は 1〜50 にしてください")
		}
		for len(t.Setups) < n {
			t.Setups = append(t.Setups, Setup{ID: len(t.Setups) + 1, Enabled: true})
		}
		for len(t.Setups) > n {
			last := t.Setups[len(t.Setups)-1]
			for i, a := range t.Assignments {
				if a.Setup == last.ID {
					return fmt.Errorf("第 %d 台は #%d が使っているので、減らせません", last.ID, t.Defs[i].Number)
				}
			}
			t.Setups = t.Setups[:len(t.Setups)-1]
		}
		s.autoAssign(t)
		return nil
	})
}

// SetSetup は、台を使える・使えないにし、メモ（使えない理由など）を書く。
// 使えなくした台で呼び出していた試合（まだ始まっていないもの）は、ほかの台に回す。
func (s *Store) SetSetup(id int, enabled bool, note string) error {
	return s.update(func(t *Tournament) error {
		for k, st := range t.Setups {
			if st.ID != id {
				continue
			}
			note = strings.TrimSpace(note)
			if utf8.RuneCountInString(note) > 40 {
				return errors.New("メモは 40 文字までにしてください")
			}
			if !enabled {
				for i, a := range t.Assignments {
					if a.Setup == id {
						if !a.StartedAt.IsZero() {
							return fmt.Errorf("第 %d 台は #%d が対戦中なので、終わってから使えなくしてください", id, t.Defs[i].Number)
						}
						delete(t.Assignments, i)
					}
				}
			}
			t.Setups[k].Enabled, t.Setups[k].Note = enabled, note
			s.autoAssign(t)
			return nil
		}
		return fmt.Errorf("第 %d 台はありません", id)
	})
}

func (s *Store) SetAnnouncement(text string) error {
	return s.update(func(t *Tournament) error {
		text = strings.TrimSpace(text)
		if utf8.RuneCountInString(text) > 200 {
			return errors.New("お知らせは 200 文字までにしてください")
		}
		t.Announcement = text
		return nil
	})
}

// SetInfo は、トップに出す大会の案内を変える。
func (s *Store) SetInfo(info Info) error {
	return s.update(func(t *Tournament) error {
		info.Lead = strings.TrimSpace(info.Lead)
		info.Date = strings.TrimSpace(info.Date)
		info.Place = strings.TrimSpace(info.Place)
		info.Rules = strings.TrimSpace(strings.ReplaceAll(info.Rules, "\r\n", "\n"))
		info.Contact = strings.TrimSpace(info.Contact)
		if utf8.RuneCountInString(info.Lead) > 120 || utf8.RuneCountInString(info.Date) > 60 || utf8.RuneCountInString(info.Place) > 100 ||
			utf8.RuneCountInString(info.Contact) > 200 || utf8.RuneCountInString(info.Rules) > 3000 {
			return errors.New("案内が長すぎます（紹介 120・日時 60・場所 100・連絡先 200・ルール 3000 文字まで）")
		}
		t.Info = info
		return nil
	})
}
