package upgrade

import (
	"io"
	"os"
	"path/filepath"
)

// replacePath swaps target with source. Windows cannot rename over an existing
// directory or a locked file, so the old entry is removed first; the caller has
// already validated that the new entry extracted cleanly.
func replacePath(source, target string) error {
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.Rename(source, target); err != nil {
		return err
	}
	return nil
}

// copyPath copies a file or a whole directory tree.
func copyPath(source, destination string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyTree(source, destination)
	}
	return copyFileFromPath(source, destination)
}

func copyFileFromPath(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, in)
	if err != nil {
		_ = out.Close()
		return err
	}
	if written != info.Size() {
		_ = out.Close()
		return io.ErrShortWrite
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
