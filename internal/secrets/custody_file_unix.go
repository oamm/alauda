//go:build !windows

package secrets

import "os"

func privateCredentialFile(_ string, info os.FileInfo, strict bool) bool {
	if strict {
		return info.Mode().Perm()&0077 == 0
	}
	return info.Mode().Perm()&0037 == 0 // permit group read for a mounted secret
}

func protectCredentialDirectory(string) error { return nil } // mkdir uses mode 0700

func syncCredentialDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
