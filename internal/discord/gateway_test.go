package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/state"
)

func TestSlashScopeAndReplay(t *testing.T) {
	s := settings()
	s.SlashApplicationID = "5"
	bot, err := New(s, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c := &control.Controller{Store: store}
	var i interaction
	if err := json.Unmarshal([]byte(`{"id":"10","application_id":"5","guild_id":"1","channel_id":"2","token":"fixture","type":2,"member":{"user":{"id":"4"}},"data":{"name":"agentkeeper","options":[{"type":3,"name":"command","value":"stop"}]}}`), &i); err != nil {
		t.Fatal(err)
	}
	i.GuildID = "99"
	if got := bot.applySlash(c, i); got != "Command rejected." {
		t.Fatal(got)
	}
	i.GuildID = "1"
	i.Member.User.ID = "99"
	if got := bot.applySlash(c, i); got != "Command rejected." {
		t.Fatal(got)
	}
	i.Member.User.ID = "4"
	if got := bot.applySlash(c, i); !strings.HasPrefix(got, "Stopped.") {
		t.Fatal(got)
	}
	i.Data.Options[0].Value = "resume"
	if got := bot.applySlash(c, i); got != "Command already handled." {
		t.Fatal(got)
	}
	st, err := store.Snapshot()
	if err != nil || !st.Paused || st.DiscordSlashCursor != "10" || st.DiscordCursor != "" {
		t.Fatalf("unexpected state: %+v, %v", st, err)
	}
}

func TestGatewayIdentifyAndResume(t *testing.T) {
	bot, err := New(settings(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ops := make(chan int, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if conn.WriteJSON(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 10000}}) != nil {
			return
		}
		var msg gatewayMessage
		if conn.ReadJSON(&msg) != nil {
			return
		}
		ops <- msg.Op
		if msg.Op == 2 {
			_ = conn.WriteJSON(map[string]any{"op": 0, "t": "READY", "s": 42,
				"d": map[string]string{"session_id": "fixture", "resume_gateway_url": gatewayURL}})
		}
		_ = conn.WriteJSON(map[string]int{"op": 7})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var session gatewaySession
	for _, expected := range []int{2, 6} {
		// The real dialer accepts only Discord WSS endpoints. Exercise the protocol over a local fixture.
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		err = bot.serveGateway(ctx, nil, &session, conn)
		conn.Close()
		if err == nil || err.Error() != "Discord gateway requested reconnect" {
			t.Fatalf("expected reconnect: %v", err)
		}
		select {
		case actual := <-ops:
			if actual != expected {
				t.Fatalf("got opcode %d, want %d", actual, expected)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if session.ID != "fixture" || session.Sequence == nil || *session.Sequence != 42 {
		t.Fatalf("resume data not retained: %+v", session)
	}
}
