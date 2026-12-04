package agent

import (
	"errors"
	"strings"
	"testing"

	"github.com/hatolife/AgentKeeper/internal/engine"
)

func TestNotStarted(t *testing.T){
	_,err:=readCommandEvents(strings.NewReader("{\"type\":\"not_started\"}\n"),Request{})
	if !errors.Is(err,engine.ErrNotStarted){t.Fatal(err)}
	for _,prefix:=range []string{"{\"type\":\"activity\"}\n","{\"type\":\"session\",\"session_id\":\"abc\"}\n"}{
		_,err:=readCommandEvents(strings.NewReader(prefix+"{\"type\":\"not_started\"}\n"),Request{})
		if err==nil||errors.Is(err,engine.ErrNotStarted){t.Fatal("accepted not_started after activity")}
	}
}
