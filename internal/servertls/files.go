package servertls

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

const serverBundle = "server.pem"

func privateMode(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func readMaterial(root *os.Root, name string, secret bool) ([]byte, error) {
	data, err := readTLSFile(root, name, secret, 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("managed TLS file is missing; restore the original certificate files")
	}
	return data, err
}

func readTLSFile(root *os.Root, name string, secret bool, max int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > max || (secret && !privateMode(info)) {
		return nil, errors.New("managed TLS files are missing, unsafe, or inaccessible; restore the original files with restricted permissions")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errors.New("managed TLS certificate material is inaccessible")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("managed TLS file changed while opening it")
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("managed TLS certificate material could not be read")
	}
	return data, nil
}

func openManagedDirectory(path string) (*os.Root, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !privateMode(info) {
		return nil, errors.New("managed TLS directory must be private and must not be a symbolic link")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errors.New("managed TLS directory could not be opened")
	}
	return root, nil
}

// Stage all first-start state before publishing the directory. A pre-created empty
// directory also works. Any nonempty directory is handled as existing state.
func initializeDirectory(path string, public, key, server []byte) error {
	parent := filepath.Dir(path)
	stage, err := os.MkdirTemp(parent, ".alauda-tls-init-")
	if err != nil {
		return errors.New("cannot stage initial TLS certificate files")
	}
	defer os.RemoveAll(stage)
	if err := protectDirectory(stage); err != nil {
		return errors.New("cannot restrict access to initial TLS certificate files")
	}
	for name, data := range map[string][]byte{"ca.crt": public, "ca.key": key, serverBundle: server} {
		f, err := os.OpenFile(filepath.Join(stage, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil || writeAndSync(f, data) != nil {
			return errors.New("cannot write initial TLS certificate files")
		}
	}
	if err := syncDirectory(stage); err != nil {
		return errors.New("cannot sync initial TLS certificate directory")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("TLS directory is not empty or could not be prepared; preserve existing certificate state")
	}
	if err := os.Rename(stage, path); err != nil {
		return errors.New("cannot publish initial TLS certificate files")
	}
	if err := syncDirectory(parent); err != nil {
		return errors.New("cannot sync the published TLS directory; inspect existing files before retrying")
	}
	return nil
}

func writeAndSync(f *os.File, data []byte) error {
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	return errors.Join(writeErr, syncErr, f.Close())
}

func replaceBundle(root *os.Root, bundle []byte) (bool, error) {
	return replaceTLSFile(root, serverBundle, bundle)
}

func replaceTLSFile(root *os.Root, target string, bundle []byte) (bool, error) {
	name := ".server-" + rand.Text()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, errors.New("cannot stage TLS state")
	}
	defer root.Remove(name)
	if err := writeAndSync(f, bundle); err != nil {
		return false, errors.New("cannot write TLS state")
	}
	if err := root.Rename(name, target); err != nil {
		return false, errors.New("cannot replace TLS state")
	}
	if err := syncDirectory(root.Name()); err != nil {
		return true, errors.New("TLS state was replaced but directory durability could not be verified")
	}
	return true, nil
}

func takeLock(path string) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || !privateMode(info)) {
		return nil, errors.New("managed TLS lock is not a private regular file")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, errors.New("cannot open managed TLS lock")
	}
	actual, err := f.Stat()
	entry, pathErr := os.Lstat(path)
	if err != nil || pathErr != nil || !entry.Mode().IsRegular() || !privateMode(entry) || !os.SameFile(entry, actual) || lockFile(f) != nil {
		f.Close()
		return nil, errors.New("managed TLS directory is locked or lock is unavailable; use one Core per directory")
	}
	return f, nil
}
