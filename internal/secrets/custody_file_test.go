package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAutomaticCredentialKeyAndStagedRotation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "security")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := protectCredentialDirectory(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "primary.key")
	if _, err := AutomaticCustody(path, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a missing protected key was silently created", err)
	}
	var concurrent sync.WaitGroup
	versions := make(chan string, 12)
	for i := 0; i < cap(versions); i++ {
		concurrent.Go(func() {
			key, err := AutomaticCustody(path, true)
			if err != nil {
				t.Error(err)
				return
			}
			versions <- key.KeyVersion()
		})
	}
	concurrent.Wait()
	close(versions)
	key, err := ReadCustodyKey(path)
	if err != nil {
		t.Fatal(err)
	}
	for version := range versions {
		if version != key.KeyVersion() {
			t.Fatal("concurrent initialization created distinct keys")
		}
	}
	profile := Profile{ID: "fixture", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://infisical.example", Direct: true,
		Environments: []string{"lab"}, Projects: []string{"p"}, ProviderEnvironments: []string{"lab"}, Paths: []string{"/monitor"}}
	p := Provider{ID: "fixture-1", Name: "Fixture", Profile: profile.ID, Method: profile.Method, CredentialSource: "Direct",
		Endpoint: profile.Endpoint, Source: "Core", Environment: "lab", Project: "p", ProviderEnvironment: "lab", Path: "/monitor", Timeout: 2}
	input := Credentials{AccessToken: "synthetic-rotation-token"}
	p.CredentialEnvelope, err = key.Seal(p, profile, input)
	if err != nil {
		t.Fatal(err)
	}
	next, err := AutomaticCustody(filepath.Join(dir, "next.key"), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := next.Open(p, profile); err == nil {
		t.Fatal("wrong rotation key opened ciphertext")
	}
	next.AddPreviousKey(key)
	if got, err := next.Open(p, profile); err != nil || got != input {
		t.Fatal("staged rotation lost previous ciphertext")
	}
	p.CredentialEnvelope, err = next.Seal(p, profile, input)
	if err != nil || CredentialKeyVersion(p.CredentialEnvelope) != next.KeyVersion() {
		t.Fatal("replacement must use the new primary key", err)
	}
	if _, err := key.Open(p, profile); err == nil {
		t.Fatal("old key opened credentials protected with the new key")
	}
	if err := os.WriteFile(path, []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := AutomaticCustody(path, true); !errors.Is(err, ErrCustodyKeyInvalid) {
		t.Fatal("corrupted key was silently replaced", err)
	}
}
