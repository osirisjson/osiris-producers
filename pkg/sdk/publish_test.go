// publish_test.go - Tests for PublishFile: private modes, containment
// against dot segments and symbolic links, no-clobber publication and
// no leftover temporary files.

package sdk

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPublishFileWritesPrivateArtifact(t *testing.T) {
	root := filepath.Join(t.TempDir(), "out")
	path := filepath.Join(root, "site-a", "doc.json")
	if err := PublishFile(root, path, []byte("{}\n")); err != nil {
		t.Fatalf("PublishFile: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "{}\n" {
		t.Fatalf("content = %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != PublishFileMode {
			t.Errorf("file mode = %v, want %v", fi.Mode().Perm(), PublishFileMode)
		}
		di, _ := os.Stat(filepath.Dir(path))
		if di.Mode().Perm() != PublishDirMode {
			t.Errorf("dir mode = %v, want %v", di.Mode().Perm(), PublishDirMode)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("leftover files next to the artifact: %v", entries)
	}
}

func TestPublishFileRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "doc.json")
	if err := PublishFile(root, path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := PublishFile(root, path, []byte("second")); !errors.Is(err, ErrFileExists) {
		t.Fatalf("second publish err = %v, want ErrFileExists", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "first" {
		t.Errorf("existing artifact was modified: %q", data)
	}
}

func TestPublishFileRefusesEscape(t *testing.T) {
	root := filepath.Join(t.TempDir(), "out")
	for _, path := range []string{
		filepath.Join(root, "..", "escape.json"),
		filepath.Join(root, "..", "out2", "x.json"),
		root,
	} {
		if err := PublishFile(root, path, []byte("x")); err == nil {
			t.Errorf("PublishFile(%q) escaped the root", path)
		}
	}
}

func TestPublishFileRefusesSymlinkedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on windows")
	}
	base := t.TempDir()
	root := filepath.Join(base, "out")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "site")); err != nil {
		t.Fatal(err)
	}
	if err := PublishFile(root, filepath.Join(root, "site", "doc.json"), []byte("x")); err == nil {
		t.Fatal("published through a symbolic link")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("wrote outside the root: %v", entries)
	}
}
