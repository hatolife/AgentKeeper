package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type Store struct {
	mu sync.Mutex
	dir string
	lock *os.File
}

// Openは永続領域を開き、二重起動を拒否する。
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil { return nil, err }
	f, err := os.OpenFile(filepath.Join(dir, "controller.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil { return nil, err }
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { f.Close(); return nil, fmt.Errorf("controller lock: %w", err) }
	s := &Store{dir: dir, lock: f}
	if _, err := s.Snapshot(); err != nil { s.Close(); return nil, err }
	return s, nil
}

// Closeは排他ロックを解放する。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil { return nil }
	err := s.lock.Close()
	s.lock = nil
	return err
}

// Snapshotはファイルから独立した状態を読み出す。
func (s *Store) Snapshot() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Updateは状態を検証し、成功時だけ原子的に保存する。
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.read()
	if err != nil { return err }
	if err := fn(&st); err != nil { return err }
	if err := st.Validate(); err != nil { return err }
	st.invalidate(time.Now())
	return s.write(st)
}

func (s *Store) read() (State, error) {
	if s.lock == nil { return State{}, fmt.Errorf("store closed") }
	return ReadSnapshot(s.dir)
}

// ReadSnapshotは原子的に置換された状態を、書き込みロックを取らずに読む。
func ReadSnapshot(dir string) (State, error) {
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if os.IsNotExist(err) { return New(), nil }
	if err != nil { return State{}, err }
	var st State
	if err := json.Unmarshal(data, &st); err != nil { return State{}, err }
	if err := st.Validate(); err != nil { return State{}, err }
	st.invalidate(time.Now())
	return st, nil
}

func (s *Store) write(st State) error {
	data, err := json.MarshalIndent(st, "", "\t")
	if err != nil { return err }
	f, err := os.CreateTemp(s.dir, ".state-")
	if err != nil { return err }
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil { return err }
	if err := f.Sync(); err != nil { return err }
	if err := f.Close(); err != nil { return err }
	if err := os.Rename(f.Name(), filepath.Join(s.dir, "state.json")); err != nil { return err }
	dir, err := os.Open(s.dir)
	if err != nil { return err }
	defer dir.Close()
	return dir.Sync()
}
