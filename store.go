package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/commission-free-dine-qr-ordering/internal/shop"
)

// Store keeps the shop — menu, tables, orders, settings — in memory and on
// disk in one plain JSON file on the owner's own machine. Writes go to a
// temporary file in the same directory and are renamed over the old one, so a
// crash or a power cut mid-service leaves the previous good file intact.
type Store struct {
	mu   sync.RWMutex
	path string
	shop *shop.Shop
}

// OpenStore loads the data file, or starts a new shop. A new shop is saved at
// once, because its staff key has to survive a restart.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, shop: shop.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(raw) == 0) {
		if err := s.save(); err != nil {
			return nil, err
		}
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	loaded := &shop.Shop{}
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	hadKey := loaded.StaffKey != ""
	loaded.Normalise()
	s.shop = loaded
	if !hadKey {
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn under a read lock. fn must not keep the pointer.
func (s *Store) Read(fn func(sh *shop.Shop)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.shop)
}

// Write runs fn under a write lock and saves if fn succeeds. Every shop
// method validates before it changes anything, so a rejected edit leaves
// memory untouched and nothing is saved.
func (s *Store) Write(fn func(sh *shop.Shop) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.shop); err != nil {
		return err
	}
	return s.save()
}

// save writes the data file atomically, readable by its owner only.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.shop, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the shop: %w", err)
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
