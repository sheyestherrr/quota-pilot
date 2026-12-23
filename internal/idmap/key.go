package idmap

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KeyFile is the name of the key file in the plugin's state directory.
const KeyFile = "idmap.key"

const keySize = 32

// Open returns the mapper for the key in dir. It creates the key on first use
// and never replaces an existing file: with another key, the IDs of running
// conversations could not be restored.
func Open(dir string) (*Mapper, error) {
	path := filepath.Join(dir, KeyFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = create(dir, path)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read or create the ID mapping key %s: %w", path, err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("invalid ID mapping key %s: expected %d hexadecimal characters", path, 2*keySize)
	}
	return New(key)
}

func create(dir, path string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, keySize)
	rand.Read(key)
	raw := []byte(hex.EncodeToString(key) + "\n")
	// Fill a temporary file first: another process must never read half a key.
	f, err := os.CreateTemp(dir, KeyFile+".*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err := fill(f, raw); err != nil {
		return nil, err
	}
	err = os.Link(f.Name(), path) // unlike a rename, never replaces a file
	if err != nil && !errors.Is(err, os.ErrExist) {
		err = createDirectly(path, raw) // the file system has no hard links
	}
	if errors.Is(err, os.ErrExist) { // another process was faster
		return os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func createDirectly(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := fill(f, raw); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func fill(f *os.File, raw []byte) error {
	_, err := f.Write(raw)
	return errors.Join(err, f.Sync(), f.Close())
}
