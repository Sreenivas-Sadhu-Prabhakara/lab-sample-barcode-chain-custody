package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/lab-sample-barcode-chain-custody/internal/custody"
)

// Store keeps the register in memory and on disk in one plain JSON file.
//
// The file holds patient names and the tubes drawn from them. It is written
// with owner-only permissions (0600) and written atomically — to a temporary
// file in the same directory, flushed, then renamed over the old one — so an
// interrupted write leaves the previous good file intact rather than half of a
// new one. Who can read it is set out in the README, exactly, including the
// cases where 0600 does not help you.
type Store struct {
	mu       sync.RWMutex
	path     string
	register *custody.Register
}

// OpenStore loads the data file, or starts an empty register if there is not
// one yet. It does not create the file until something is saved.
//
// A file that fails verification is refused, not loaded. A custody tool whose
// own record is broken must not go on telling people whose blood is in which
// tube; it must say so and stop.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, register: custody.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	loaded := custody.New()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	loaded.Normalise()
	if err := loaded.Verify(); err != nil {
		return nil, fmt.Errorf("the custody record in %s does not check out: %w\n\nNothing has been changed. Keep a copy of that file, then take it to whoever maintains it: a broken chain means an entry was edited or removed outside this tool", absolute, err)
	}
	s.register = loaded
	return s, nil
}

// Path is where the data file lives, printed at startup and shown in the
// interface so whoever is using it always knows which file they are writing.
func (s *Store) Path() string { return s.path }

// Read runs fn against the register under a read lock.
func (s *Store) Read(fn func(r *custody.Register)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.register)
}

// Write runs fn against the register under a write lock and saves the file if
// fn succeeds.
//
// A scan is the awkward case: a refused scan is appended to the log and then
// returns an error, and that entry has to be saved. So Write saves whenever fn
// reports that something was written, whether or not it also reports an error,
// and returns the error afterwards.
func (s *Store) Write(fn func(r *custody.Register) (changed bool, err error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed, err := fn(s.register)
	if changed {
		if saveErr := s.save(); saveErr != nil {
			return saveErr
		}
	}
	return err
}

// save writes the data file atomically.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.register, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the register: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// Patient names and the tubes drawn from them. Owner only.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
