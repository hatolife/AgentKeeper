package codex

import (
	"strings"
	"testing"
)

// FuzzReadEventsは破損したJSONLとセッションIDの混在を検証する。
func FuzzReadEvents(f *testing.F) {
	f.Add("", "")
	f.Add("{\"type\":\"turn.completed\"}", testID)
	f.Add("{\"type\":\"thread.started\",\"thread_id\":\""+testID+"\"}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"{}\"}}\n{\"type\":\"turn.completed\"}\n", testID)
	f.Fuzz(func(t *testing.T, stream, session string) {
		if len(stream)>1<<20||len(session)>512{return}
		if session!=""&&!uuid.MatchString(session){return}
		result,err:=readEvents(strings.NewReader(stream),Request{SessionID:session})
		if err==nil {
			if !uuid.MatchString(result.SessionID)||strings.TrimSpace(result.Message)==""{t.Fatal("invalid successful result")}
			if session!=""&&session!=result.SessionID{t.Fatal("resumed wrong session")}
		}
	})
}
