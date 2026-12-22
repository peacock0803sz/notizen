package repolink

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tempDir returns a symlink-free temp directory. On macOS t.TempDir lives
// under /var, a symlink, which the physical path comparisons must not see;
// production callers hand PathsOverlap normalized paths for the same reason.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func readLink(t *testing.T, link string) string {
	t.Helper()
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func caseInsensitiveFS(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "casecheck"), "")
	_, err := os.Stat(filepath.Join(dir, "CASECHECK"))
	return err == nil
}

func TestResolveUnder(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(t *testing.T, base string)
		components []string
		wantExists bool
		wantErr    bool
	}{
		{
			name:       "all real directories",
			setup:      func(t *testing.T, base string) { mkdirAll(t, filepath.Join(base, "docs", "superpowers")) },
			components: []string{"docs", "superpowers"},
			wantExists: true,
		},
		{
			name:       "first element missing",
			setup:      func(t *testing.T, base string) {},
			components: []string{"docs", "superpowers"},
			wantExists: false,
		},
		{
			name:       "last element missing",
			setup:      func(t *testing.T, base string) { mkdirAll(t, filepath.Join(base, "docs")) },
			components: []string{"docs", "superpowers"},
			wantExists: false,
		},
		{
			name: "intermediate symlink",
			setup: func(t *testing.T, base string) {
				mkdirAll(t, filepath.Join(base, "real"))
				symlink(t, filepath.Join(base, "real"), filepath.Join(base, "docs"))
			},
			components: []string{"docs", "superpowers"},
			wantErr:    true,
		},
		{
			name:       "intermediate regular file",
			setup:      func(t *testing.T, base string) { writeFile(t, filepath.Join(base, "docs"), "not a dir") },
			components: []string{"docs", "superpowers"},
			wantErr:    true,
		},
		{name: "empty component", components: []string{"docs", ""}, wantErr: true},
		{name: "dot component", components: []string{"."}, wantErr: true},
		{name: "dotdot component", components: []string{".."}, wantErr: true},
		{name: "absolute component", components: []string{"/etc"}, wantErr: true},
		{name: "component with separator", components: []string{"a/b"}, wantErr: true},
		{name: "invalid after missing", components: []string{"missing", "..", ".."}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := tempDir(t)
			if tc.setup != nil {
				tc.setup(t, base)
			}
			path, exists, err := ResolveUnder(base, tc.components...)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got path %q exists %v", path, exists)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(append([]string{base}, tc.components...)...)
			if path != want {
				t.Errorf("path: got %q, want full candidate %q", path, want)
			}
			if exists != tc.wantExists {
				t.Errorf("exists: got %v, want %v", exists, tc.wantExists)
			}
		})
	}
}

func TestResolveUnder_CandidateUsableAsDanglingTarget(t *testing.T) {
	base := tempDir(t)
	candidate, exists, err := ResolveUnder(base, "docs", "superpowers")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("expected candidate to be absent")
	}
	link := filepath.Join(tempDir(t), "link")
	symlink(t, candidate, link)
	if got := readLink(t, link); got != filepath.Join(base, "docs", "superpowers") {
		t.Errorf("dangling link target: got %q", got)
	}
}

func TestEnsureSymlink_CreatesFromCleanRoot(t *testing.T) {
	base := tempDir(t)
	target := filepath.Join(base, "repo", "docs")
	mkdirAll(t, target)
	linkDir := filepath.Join(base, "source", "Agents", "Superpowers", "demo")

	action, err := EnsureSymlink(linkDir, target)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionCreated {
		t.Errorf("action: got %q, want %q", action, ActionCreated)
	}
	info, err := os.Lstat(linkDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("expected a symlink")
	}
	if got := readLink(t, linkDir); got != target {
		t.Errorf("target: got %q, want %q", got, target)
	}
}

func TestEnsureSymlink_SkipsCorrect(t *testing.T) {
	base := tempDir(t)
	target := filepath.Join(base, "target")
	linkDir := filepath.Join(base, "link")
	symlink(t, target, linkDir)

	action, err := EnsureSymlink(linkDir, target)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionSkipped {
		t.Errorf("action: got %q, want %q", action, ActionSkipped)
	}
}

func TestEnsureSymlink_UpdatesWrongTarget(t *testing.T) {
	base := tempDir(t)
	target := filepath.Join(base, "target")
	parent := filepath.Join(base, "parent")
	mkdirAll(t, parent)
	linkDir := filepath.Join(parent, "link")
	symlink(t, "/wrong/target", linkDir)

	action, err := EnsureSymlink(linkDir, target)
	if err != nil {
		t.Fatal(err)
	}
	if action != ActionUpdated {
		t.Errorf("action: got %q, want %q", action, ActionUpdated)
	}
	if got := readLink(t, linkDir); got != target {
		t.Errorf("target: got %q, want %q", got, target)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("expected only the link in %s, got %d entries", parent, len(entries))
	}
}

func TestEnsureSymlink_KeepsOldLinkWhenTempCreationFails(t *testing.T) {
	base := tempDir(t)
	parent := filepath.Join(base, "parent")
	mkdirAll(t, parent)
	linkDir := filepath.Join(parent, "link")
	symlink(t, "/wrong/target", linkDir)
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	if _, err := EnsureSymlink(linkDir, filepath.Join(base, "target")); err == nil {
		t.Fatal("expected error")
	}
	if got := readLink(t, linkDir); got != "/wrong/target" {
		t.Errorf("old link should survive, got %q", got)
	}
}

func TestEnsureSymlink_KeepsOldLinkWhenSymlinkFails(t *testing.T) {
	base := tempDir(t)
	parent := filepath.Join(base, "parent")
	mkdirAll(t, parent)
	linkDir := filepath.Join(parent, "link")
	symlink(t, "/wrong/target", linkDir)

	// A NUL byte makes os.Symlink itself fail, after the temp name was
	// already reserved and released.
	if _, err := EnsureSymlink(linkDir, "bad\x00target"); err == nil {
		t.Fatal("expected error")
	}
	if got := readLink(t, linkDir); got != "/wrong/target" {
		t.Errorf("old link should survive, got %q", got)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("expected only the link in %s, got %d entries", parent, len(entries))
	}
}

func TestEnsureSymlink_RealDirectoryError(t *testing.T) {
	base := tempDir(t)
	target := filepath.Join(base, "target")
	linkDir := filepath.Join(base, "link")
	mkdirAll(t, linkDir)
	writeFile(t, filepath.Join(linkDir, "note.md"), "keep me")

	_, err := EnsureSymlink(linkDir, target)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "manually") {
		t.Errorf("error should advise manual migration, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(linkDir, "note.md")); err != nil {
		t.Errorf("directory contents must be untouched: %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Errorf("target must not be created, stat err: %v", err)
	}
}

func TestEnsureSymlink_RegularFileError(t *testing.T) {
	base := tempDir(t)
	linkDir := filepath.Join(base, "link")
	writeFile(t, linkDir, "a file")

	if _, err := EnsureSymlink(linkDir, filepath.Join(base, "target")); err == nil {
		t.Fatal("expected error")
	}
}

func TestPathsOverlap(t *testing.T) {
	insensitive := caseInsensitiveFS(t)
	cases := []struct {
		name string
		skip func() bool
		ab   func(t *testing.T, base string) (string, string)
		want bool
	}{
		{
			name: "same existing path",
			ab: func(t *testing.T, base string) (string, string) {
				mkdirAll(t, filepath.Join(base, "d"))
				return filepath.Join(base, "d"), filepath.Join(base, "d")
			},
			want: true,
		},
		{
			name: "linkDir under target",
			ab: func(t *testing.T, base string) (string, string) {
				target := filepath.Join(base, "specs")
				mkdirAll(t, target)
				return filepath.Join(target, "source", "Agents", "Specs", "demo"), target
			},
			want: true,
		},
		{
			name: "target under linkDir",
			ab: func(t *testing.T, base string) (string, string) {
				linkDir := filepath.Join(base, "link")
				mkdirAll(t, linkDir)
				return linkDir, filepath.Join(linkDir, "sub", "target")
			},
			want: true,
		},
		{
			name: "existing siblings",
			ab: func(t *testing.T, base string) (string, string) {
				mkdirAll(t, filepath.Join(base, "x"))
				mkdirAll(t, filepath.Join(base, "y"))
				return filepath.Join(base, "x"), filepath.Join(base, "y")
			},
			want: false,
		},
		{
			name: "missing siblings",
			ab: func(t *testing.T, base string) (string, string) {
				return filepath.Join(base, "x", "deep"), filepath.Join(base, "y", "deep")
			},
			want: false,
		},
		{
			name: "containment across existing intermediate directories",
			ab: func(t *testing.T, base string) (string, string) {
				target := filepath.Join(base, "specs")
				mkdirAll(t, filepath.Join(target, "source", "Agents"))
				return filepath.Join(target, "source", "Agents", "Specs", "demo"), target
			},
			want: true,
		},
		{
			name: "correct symlink is not overlap",
			ab: func(t *testing.T, base string) (string, string) {
				target := filepath.Join(base, "target")
				mkdirAll(t, target)
				link := filepath.Join(base, "link")
				symlink(t, target, link)
				return link, target
			},
			want: false,
		},
		{
			name: "wrong-target symlink is not overlap",
			ab: func(t *testing.T, base string) (string, string) {
				target := filepath.Join(base, "target")
				mkdirAll(t, target)
				link := filepath.Join(base, "link")
				symlink(t, "/somewhere/else", link)
				return link, target
			},
			want: false,
		},
		{
			name: "symlink placed inside target",
			ab: func(t *testing.T, base string) (string, string) {
				target := filepath.Join(base, "target")
				mkdirAll(t, target)
				link := filepath.Join(target, "link")
				symlink(t, "/somewhere/else", link)
				return link, target
			},
			want: true,
		},
		{
			name: "case-variant spelling of the same entity",
			skip: func() bool { return !insensitive },
			ab: func(t *testing.T, base string) (string, string) {
				mkdirAll(t, filepath.Join(base, "Repo"))
				return filepath.Join(base, "repo", "docs"), filepath.Join(base, "Repo")
			},
			want: true,
		},
		{
			name: "unresolved elements match case-insensitively",
			ab: func(t *testing.T, base string) (string, string) {
				mkdirAll(t, filepath.Join(base, "zone"))
				return filepath.Join(base, "zone", "Specs", "x"), filepath.Join(base, "zone", "specs")
			},
			want: true,
		},
		{
			name: "existing distinct case-variant trees stay separate",
			skip: func() bool { return insensitive },
			ab: func(t *testing.T, base string) (string, string) {
				mkdirAll(t, filepath.Join(base, "Tree", "Agents"))
				mkdirAll(t, filepath.Join(base, "tree", "Agents"))
				return filepath.Join(base, "Tree", "Agents", "demo"), filepath.Join(base, "tree", "Agents", "demo", "repo")
			},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip != nil && tc.skip() {
				t.Skip("not applicable on this filesystem")
			}
			base := tempDir(t)
			a, b := tc.ab(t, base)
			got, err := PathsOverlap(a, b)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("PathsOverlap(%q, %q): got %v, want %v", a, b, got, tc.want)
			}
		})
	}
}

func TestPathsOverlap_PermissionError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	base := tempDir(t)
	locked := filepath.Join(base, "locked")
	mkdirAll(t, filepath.Join(locked, "inner"))
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	if _, err := PathsOverlap(filepath.Join(locked, "inner", "x"), filepath.Join(base, "other")); err == nil {
		t.Fatal("expected permission error to propagate")
	}
}
