package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrCustodyKeyInvalid = errors.New("invalid or unprotected provider encryption key")

func ReadCustodyKey(path string) (*Custody, error) {
	info, err := os.Stat(path) // accepts the projected symlink used by Kubernetes
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 128 || !privateCredentialFile(path, info, false) {
		return nil, ErrCustodyKeyInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, ErrCustodyKeyInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, 129))
	defer clear(data)
	if err != nil || len(data) > 128 {
		return nil, ErrCustodyKeyInvalid
	}
	key := NewCustody(strings.TrimSpace(string(data)))
	if key == nil {
		return nil, ErrCustodyKeyInvalid
	}
	return key, nil
}

func (c *Custody) AddPreviousKey(previous *Custody) {
	if c != nil && previous != nil && c.KeyVersion() != previous.KeyVersion() {
		c.previous = previous
	}
}

// AutomaticCustody opens a persistent key. Initialization publishes a fully synced
// file without replacing a winner, even when multiple processes share the directory.
func AutomaticCustody(path string, initialize bool) (*Custody, error) {
	dir := filepath.Dir(path)
	if initialize {
		if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
			return nil, err
		}
		if err := os.Mkdir(dir, 0700); err == nil {
			if err := protectCredentialDirectory(dir); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !privateCredentialFile(dir, info, true) {
		return nil, ErrCustodyKeyInvalid
	}
	load := func() (*Custody, error) {
		entry, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !entry.Mode().IsRegular() || !privateCredentialFile(path, entry, true) {
			return nil, ErrCustodyKeyInvalid
		}
		return ReadCustodyKey(path)
	}
	if key, err := load(); !errors.Is(err, os.ErrNotExist) || !initialize {
		return key, err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	defer clear(key[:])
	encoded := make([]byte, base64.StdEncoding.EncodedLen(len(key)))
	defer clear(encoded)
	base64.StdEncoding.Encode(encoded, key[:])
	f, err := os.CreateTemp(dir, ".provider-key-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(encoded)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return nil, err
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := syncCredentialDirectory(dir); err != nil {
		return nil, err
	}
	return load()
}
