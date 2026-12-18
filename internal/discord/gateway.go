package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hatolife/AgentKeeper/internal/control"
	"github.com/hatolife/AgentKeeper/internal/state"
)

const gatewayURL = "wss://gateway.discord.gg"

var interactionToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,512}$`)

type interaction struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	GuildID       string `json:"guild_id"`
	ChannelID     string `json:"channel_id"`
	Token         string `json:"token"`
	Type          int    `json:"type"`
	Member        struct {
		User struct {
			ID  string `json:"id"`
			Bot bool   `json:"bot"`
		} `json:"user"`
	} `json:"member"`
	Data struct {
		Name    string `json:"name"`
		Options []struct {
			Name  string `json:"name"`
			Type  int    `json:"type"`
			Value string `json:"value"`
		} `json:"options"`
	} `json:"data"`
}

func (b *Bot) slashCommand(i interaction) (string, bool) {
	if i.Type != 2 || i.ApplicationID != b.Settings.SlashApplicationID ||
		i.GuildID != b.Settings.GuildID || i.ChannelID != b.Settings.ChannelID ||
		i.Member.User.Bot || !b.Settings.allowed(i.Member.User.ID) ||
		i.Data.Name != "agentkeeper" || len(i.Data.Options) != 1 {
		return "", false
	}
	option := i.Data.Options[0]
	command := strings.TrimSpace(option.Value)
	return command, option.Name == "command" && option.Type == 3 && command != "" && len(command) <= 4096
}

func (b *Bot) applySlash(c *control.Controller, i interaction) string {
	command, ok := b.slashCommand(i)
	if !ok || snowflake(i.ID) == 0 || !interactionToken.MatchString(i.Token) {
		return "Command rejected."
	}
	scope := b.Settings.scope() + ":" + b.Settings.SlashApplicationID
	reply := "Command already handled."
	interrupt := false
	err := c.Store.Update(func(st *state.State) error {
		if st.DiscordSlashScope == scope && snowflake(i.ID) <= snowflake(st.DiscordSlashCursor) {
			return errNoCursorChange
		}
		var err error
		reply, interrupt, err = control.ApplyState(st, command, time.Now())
		if err != nil {
			reply, interrupt = "Command rejected.", false
		}
		st.DiscordSlashScope, st.DiscordSlashCursor = scope, i.ID
		return nil
	})
	if err == errNoCursorChange {
		return "Command already handled."
	}
	if err != nil {
		return "Command unavailable."
	}
	if interrupt {
		c.Interrupt()
	}
	return reply
}

func (b *Bot) replySlash(ctx context.Context, c *control.Controller, raw json.RawMessage) {
	var i interaction
	if json.Unmarshal(raw, &i) != nil || i.Type != 2 || i.ApplicationID != b.Settings.SlashApplicationID ||
		snowflake(i.ID) == 0 || !interactionToken.MatchString(i.Token) || i.Data.Name != "agentkeeper" {
		return
	}
	reply := []rune(b.applySlash(c, i))
	if len(reply) > 1800 {
		reply = reply[:1800]
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	_ = b.request(ctx, http.MethodPost, "/interactions/"+i.ID+"/"+i.Token+"/callback",
		map[string]any{"type": 4, "data": map[string]any{"content": string(reply), "flags": 64,
			"allowed_mentions": map[string]any{"parse": []string{}}}}, nil)
}

type gatewayMessage struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d"`
	Seq  *int            `json:"s"`
	Type string          `json:"t"`
}

type gatewaySession struct {
	ID       string `json:"session_id"`
	Resume   string `json:"resume_gateway_url"`
	Sequence *int   `json:"-"`
}

func (s *gatewaySession) endpoint() string {
	u, err := url.Parse(s.Resume)
	if err == nil && u.Scheme == "wss" && u.User == nil && u.Port() == "" &&
		(u.Hostname() == "gateway.discord.gg" ||
			(strings.HasPrefix(u.Hostname(), "gateway-") && strings.HasSuffix(u.Hostname(), ".discord.gg"))) {
		return "wss://" + u.Hostname()
	}
	return gatewayURL
}

// RunGatewayは従来のメンション監視と独立してスラッシュ指示を受信する。
func (b *Bot) RunGateway(ctx context.Context, c *control.Controller) {
	var session gatewaySession
	registered := false
	delay := time.Second
	for ctx.Err() == nil {
		if !registered {
			if err := b.Verify(ctx); err == nil {
				err = b.request(ctx, http.MethodPost, "/applications/"+b.Settings.SlashApplicationID+"/guilds/"+b.Settings.GuildID+"/commands",
					map[string]any{"name": "agentkeeper", "description": "AgentKeeper control",
						"options": []map[string]any{{"type": 3, "name": "command", "description": "status, tasks, pause, stop, resume, or a task instruction", "required": true}}}, nil)
				registered = err == nil
			}
		}
		if registered {
			start := time.Now()
			err := b.gatewayConnection(ctx, c, &session)
			if closeError, ok := err.(*websocket.CloseError); ok {
				switch closeError.Code {
				case 4004, 4010, 4011, 4012, 4013, 4014:
					return
				case 4007, 4009:
					session = gatewaySession{}
				}
			}
			if time.Since(start) > time.Minute {
				delay = time.Second
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(2*delay, time.Minute)
	}
}

func (b *Bot) gatewayConnection(ctx context.Context, c *control.Controller, session *gatewaySession) error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, resp, err := dialer.DialContext(ctx, session.endpoint()+"/?v=10&encoding=json", nil)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return err
	}
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	return b.serveGateway(ctx, c, session, conn)
}

func (b *Bot) serveGateway(ctx context.Context, c *control.Controller, session *gatewaySession, conn *websocket.Conn) error {
	conn.SetReadLimit(2 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var hello gatewayMessage
	if err := conn.ReadJSON(&hello); err != nil {
		return err
	}
	var interval struct {
		Millis int `json:"heartbeat_interval"`
	}
	if hello.Op != 10 || json.Unmarshal(hello.Data, &interval) != nil ||
		interval.Millis < 1000 || interval.Millis > 120000 {
		return fmt.Errorf("invalid Discord gateway hello")
	}
	_ = conn.SetReadDeadline(time.Time{})
	write := func(op int, data any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(map[string]any{"op": op, "d": data})
	}
	var err error
	if session.ID == "" || session.Sequence == nil {
		err = write(2, map[string]any{"token": b.token, "intents": 0,
			"properties": map[string]string{"os": "linux", "browser": "AgentKeeper", "device": "AgentKeeper"}})
	} else {
		err = write(6, map[string]any{"token": b.token, "session_id": session.ID, "seq": session.Sequence})
	}
	if err != nil {
		return err
	}
	incoming := make(chan gatewayMessage)
	failure := make(chan error, 1)
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			var message gatewayMessage
			if err := conn.ReadJSON(&message); err != nil {
				failure <- err
				return
			}
			select {
			case incoming <- message:
			case <-readCtx.Done():
				return
			}
		}
	}()
	period := time.Duration(interval.Millis) * time.Millisecond
	timer := time.NewTimer(time.Duration(rand.Int64N(int64(period))))
	defer timer.Stop()
	awaitingAck := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failure:
			return err
		case <-timer.C:
			if awaitingAck {
				return fmt.Errorf("Discord gateway heartbeat unacknowledged")
			}
			if err := write(1, session.Sequence); err != nil {
				return err
			}
			awaitingAck = true
			timer.Reset(period)
		case message := <-incoming:
			switch message.Op {
			case 0:
				if message.Seq != nil {
					session.Sequence = message.Seq
				}
				switch message.Type {
				case "READY":
					if err := json.Unmarshal(message.Data, session); err != nil {
						return err
					}
				case "INTERACTION_CREATE":
					b.replySlash(ctx, c, message.Data)
				}
			case 1:
				if err := write(1, session.Sequence); err != nil {
					return err
				}
				awaitingAck = true
			case 7:
				return fmt.Errorf("Discord gateway requested reconnect")
			case 9:
				if string(message.Data) != "true" {
					*session = gatewaySession{}
				}
				return fmt.Errorf("Discord gateway session invalid")
			case 11:
				awaitingAck = false
			}
		}
	}
}
