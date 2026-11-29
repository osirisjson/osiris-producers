// publish.go - Private, contained and atomic file publication for
// OSIRIS JSON producer artifacts (documents and sidecar reports).
//
// PublishFile writes one artifact below an output root with these
// guarantees:
//
//   - containment: the target must resolve strictly inside root, and
//     no directory between root and the target may be a symbolic
//     link, so a label used in a path segment can never steer a write
//     outside the chosen output directory;
//   - privacy: directories created here are 0700 and the artifact is
//     0600, independent of the process umask (an exported topology is
//     sensitive even without secrets);
//   - atomicity: data goes to a temporary file in the target
//     directory, is synced and closed, then published under its final
//     name, so a reader never sees a partial artifact and a failed
//     write leaves every existing file untouched;
//   - no silent overwrite: publication fails with [ErrFileExists] when
//     the final name already exists.
//
// For the OSIRIS JSON Producer SDK reference see [OSIRIS-ADG-PR-SDK-1.0].
//
// [OSIRIS-ADG-PR-SDK-1.0]: https://github.com/osirisjson/osiris-producers/blob/main/docs/guidelines/v1.0/OSIRIS-PRODUCER-SDK.md

package sdk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// PublishDirMode is the mode of every directory PublishFile
	// creates.
	PublishDirMode fs.FileMode = 0o700
	// PublishFileMode is the mode of every artifact PublishFile
	// writes.
	PublishFileMode fs.FileMode = 0o600
)

// ErrFileExists is returned by PublishFile when the final artifact
// path already exists; nothing is overwritten.
var ErrFileExists = errors.New("output file already exists")

// PublishFile atomically writes data at path, which must lie strictly
// inside root (see the file comment for the guarantees). Missing
// directories, including root itself, are created with
// [PublishDirMode].
func PublishFile(root, path string, data []byte) error {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("output path escapes the output directory")
	}
	if err := os.MkdirAll(root, PublishDirMode); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}

	// Walk every directory below root, creating missing ones and
	// refusing symbolic links, so the final directory is reached only
	// through plain directories this check has seen.
	dir := root
	for seg := range strings.SplitSeq(filepath.Dir(rel), string(filepath.Separator)) {
		if seg == "." || seg == "" {
			continue
		}
		dir = filepath.Join(dir, seg)
		if err := os.Mkdir(dir, PublishDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("creating output directory: %w", err)
		}
		fi, err := os.Lstat(dir)
		if err != nil {
			return fmt.Errorf("checking output directory: %w", err)
		}
		if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("output directory %q is not a plain directory", seg)
		}
	}

	if _, err := os.Lstat(path); err == nil {
		return ErrFileExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking output file: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".osiris-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temporary file: %w", err)
	}
	tmpName := tmp.Name()
	published := false
	defer func() {
		if !published {
			os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(PublishFileMode); err != nil {
		tmp.Close()
		return fmt.Errorf("setting file mode: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("syncing temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temporary file: %w", err)
	}
	if err := linkNoClobber(tmpName, path); err != nil {
		return err
	}
	published = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// linkNoClobber moves the completed temporary file to its final name
// without replacing an existing file. A hard link fails atomically
// when the target exists; where hard links are unsupported (some
// network and FAT filesystems) it falls back to a rename after a
// fresh existence check, which narrows but cannot fully close the
// race on such filesystems.
func linkNoClobber(tmpName, path string) error {
	if err := os.Link(tmpName, path); err == nil {
		os.Remove(tmpName)
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return ErrFileExists
	}
	if _, err := os.Lstat(path); err == nil {
		return ErrFileExists
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("publishing output file: %w", err)
	}
	return nil
}
