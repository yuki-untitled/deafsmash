package web

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/yuki-untitled/deafsmash/internal/push"
	"github.com/yuki-untitled/deafsmash/internal/store"
)

// Pusher は、通知を送るもの（push.Service。テストでは差し替える）。
type Pusher interface {
	PublicKey() string
	Add(token string, sub push.Subscription) error
	Remove(token, endpoint string) error
	Has(token, endpoint string) bool
	Send(token string, m push.Message) (int, error)
}

// callKey は、1 回の呼び出しを表す。呼び直すと呼んだ時刻が変わるので、また送る。
func callKey(m store.MatchView) string {
	return fmt.Sprintf("%d@%d", m.Number, m.CalledAt.UnixNano())
}

// WatchCalls は、試合が呼ばれるたびに、その 2 人のスマホに通知を送る。ctx が終わるまで続く。
// 起動したときに、もう呼ばれている試合には送らない（再起動で同じ通知が届かないように）。
func (s *Server) WatchCalls(ctx context.Context) {
	if s.Push == nil {
		return
	}
	ch, unsub := s.Store.Subscribe()
	defer unsub()
	sent := map[string]bool{}
	for _, m := range s.Store.View().Called {
		sent[callKey(m)] = true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
		}
		v := s.Store.View()
		next := map[string]bool{}
		for _, m := range v.Called {
			k := callKey(m)
			next[k] = true
			if sent[k] || m.State != store.StateCalled {
				continue
			}
			for i, p := range m.Players {
				if p.Token == "" {
					continue
				}
				msg := callMessage(v.Name, m, i, p.Token)
				go func() {
					if n, err := s.Push.Send(p.Token, msg); err != nil {
						log.Printf("push: #%d %s: %d 件届いた、失敗あり: %v", m.Number, p.Name, n, err)
					}
				}()
			}
		}
		sent = next
	}
}

// callMessage は、呼び出しの通知の文。i は、その人が試合のどちら側か。
func callMessage(name string, m store.MatchView, i int, token string) push.Message {
	opp := m.Players[1-i].Name
	return push.Message{
		Title: fmt.Sprintf("呼び出し: 第 %d 台", m.Setup),
		Body:  fmt.Sprintf("vs %s（#%d %s）\n台に行って、運営から対戦カードを受け取ってください。", opp, m.Number, m.Label),
		URL:   "/p/" + token,
		Tag:   "call",
	}
}

// testMessage は、「テストの通知を送る」で送る文。
func testMessage(name, token string) push.Message {
	return push.Message{
		Title: name,
		Body:  "通知はオンです。試合が呼ばれると、このように届きます。（" + time.Now().Format("15:04") + "）",
		URL:   "/p/" + token,
		Tag:   "test",
	}
}
