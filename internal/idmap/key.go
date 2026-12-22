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
		return nil, fmt.Errorf("invalid ID mapping key %s: expected %d hexadecimal characters; restore the file from a backup, or delete it to create a new key", path, 2*keySize)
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
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) { // another process was faster
		return os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	_, err = f.Write(raw)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return raw, nil
}
