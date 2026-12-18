package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// socketRootは独立したnative配置のビルド時に指定する。
var socketRoot = "/run/agentkeeper-agents"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-print-socket-root" {
		fmt.Println(socketRoot)
		return
	}
	log.SetFlags(log.Ltime | log.Lshortfile)
	log.SetOutput(os.Stderr)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Stdin, os.Stdout); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

// runは役割に固定したソケットへ要求とイベントを中継する。
func run(ctx context.Context, input io.Reader, output io.Writer) error {
	return runAt(ctx, input, output, socketRoot)
}

func runAt(ctx context.Context, input io.Reader, output io.Writer, root string) error {
	data, err := io.ReadAll(io.LimitReader(input, 2<<20+1))
	if err != nil || len(data) > 2<<20 {
		return errors.New("invalid request size")
	}
	var r struct {
		Role string `json:"role"`
	}
	if json.Unmarshal(data, &r) != nil || (r.Role != "worker" && r.Role != "supervisor") {
		return errors.New("invalid role")
	}
	var dial net.Dialer
	c, err := dial.DialContext(ctx, "unix", root+"/"+r.Role+"/control.sock")
	if err != nil {
		return json.NewEncoder(output).Encode(map[string]string{"type": "not_started"})
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(46 * time.Minute))
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			c.Close()
		case <-done:
		}
	}()
	if _, err := io.Copy(c, bytes.NewReader(append(bytes.TrimSpace(data), '\n'))); err != nil {
		return err
	}
	_, err = io.Copy(output, c)
	return err
}
