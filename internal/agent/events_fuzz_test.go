package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

// FuzzReadCommandEventsは外部エージェントの不正イベントを検証する。
func FuzzReadCommandEvents(f *testing.F) {
	f.Add("", "")
	f.Add("{\"type\":\"not_started\"}", "")
	f.Add("{\"type\":\"session\",\"session_id\":\"ses_a\"}\n{\"type\":\"result\",\"message\":{}}\n", "ses_a")
	f.Fuzz(func(t *testing.T, stream, session string) {
		if len(stream)>1<<20||len(session)>512{return}
		if session!=""&&!validSessionID(session){return}
		result,err:=readCommandEvents(strings.NewReader(stream),Request{SessionID:session})
		if err==nil {
			if !validSessionID(result.SessionID)||!json.Valid([]byte(result.Message))||!strings.HasPrefix(result.Message,"{"){t.Fatal("invalid successful result")}
			if session!=""&&session!=result.SessionID{t.Fatal("resumed wrong session")}
		}
	})
}
