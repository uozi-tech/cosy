package settings

import (
	"os"
	"path/filepath"
)

// writeAtomically replaces the file at path. An existing file keeps its mode, a
// new one can only be read by its owner, since it holds secrets.
func writeAtomically(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// CreateTemp picks a name nobody can guess, so nobody can have put a
	// symlink there, and creates the file with mode 0600.
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()

	if info, statErr := os.Stat(path); statErr == nil {
		if err = f.Chmod(info.Mode().Perm()); err != nil {
			return err
		}
	}

	if _, err = f.Write(data); err != nil {
		return err
	}

	if err = f.Sync(); err != nil {
		return err
	}

	if err = f.Close(); err != nil {
		return err
	}

	return os.Rename(f.Name(), path)
}
