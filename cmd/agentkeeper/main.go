package main

import (
	"flag"
	"log"
	"os"

	"github.com/hatolife/AgentKeeper/internal/config"
)

func init() {
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime | log.Lshortfile)
}

func main() {
	path := flag.String("config", "configs/example.json", "設定ファイル")
	flag.Parse()
	if err := run(*path); err != nil { log.Print(err); os.Exit(1) }
}

// runは起動時の設定を検証する。
func run(path string) error {
	cfg, err := config.Load(path)
	if err != nil { return err }
	log.Printf("configuration validated: state_dir=%q poll=%ds stall=%ds", cfg.StateDir, cfg.PollSeconds, cfg.StallSeconds)
	return nil
}
