package agentlink

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testRemote = "https://github.com/octo/widgets.git"

// initRepo creates a git repository with an optional origin remote and
// returns its canonical path.
func initRepo(t *testing.T, remote string) string {
	t.Helper()
	// Isolate git from the developer's global/system config (e.g. signing
	// or url.insteadOf rewrites).
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	dir := canonical(t, t.TempDir())
	runGit(t, dir, "init", "-b", "main")
	if remote != "" {
		runGit(t, dir, "remote", "add", "origin", remote)
	}
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %s", args, out)
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func mkdirAll(t *testing.T, elems ...string) string {
	t.Helper()
	dir := filepath.Join(elems...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func resultFor(t *testing.T, results []Result, kind string) Result {
	t.Helper()
	for _, r := range results {
		if r.Kind == kind {
			return r
		}
	}
	t.Fatalf("no result for kind %q in %+v", kind, results)
	return Result{}
}

func assertSymlink(t *testing.T, link, want string) {
	t.Helper()
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", link, err)
	}
	if got != want {
		t.Errorf("symlink %s -> %s, want %s", link, got, want)
	}
}

func TestParseRemoteURL(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"https://github.com/octo/widgets.git", "octo/widgets"},
		{"https://github.com/octo/widgets", "octo/widgets"},
		{"https://github.com/octo/widgets/", "octo/widgets"},
		{"https://github.com/octo/widgets.git/", "octo/widgets"},
		{"https://github.com/octo/Widgets.vim\n", "octo/Widgets.vim"},
		{"git@github.com:octo/widgets.git", "octo/widgets"},
		{"github.com:octo/widgets", "octo/widgets"},
		{"ssh://git@example.com:2222/octo/widgets.git", "octo/widgets"},
		{"https://gitlab.com/group/subgroup/widgets.git", "subgroup/widgets"},
	}
	for _, tt := range tests {
		got, err := ParseRemoteURL(tt.raw)
		if err != nil {
			t.Errorf("ParseRemoteURL(%q) error = %v", tt.raw, err)
			continue
		}
		if got.String() != tt.want {
			t.Errorf("ParseRemoteURL(%q) = %s, want %s", tt.raw, got, tt.want)
		}
	}
}

func TestParseRemoteURL_Rejects(t *testing.T) {
	for _, raw := range []string{
		"",
		"/srv/git/widgets.git",
		"../widgets",
		"file:///srv/git/octo/widgets.git",
		"https://github.com/widgets.git",
		"git@github.com:widgets.git",
		"https://github.com/octo/..",
	} {
		if got, err := ParseRemoteURL(raw); err == nil {
			t.Errorf("ParseRemoteURL(%q) = %s, want error", raw, got)
		}
	}
}

func TestParseSlug(t *testing.T) {
	got, err := ParseSlug("octo/widgets")
	if err != nil {
		t.Fatalf("ParseSlug() error = %v", err)
	}
	if got != (Slug{Owner: "octo", Name: "widgets"}) {
		t.Errorf("ParseSlug() = %+v", got)
	}
	for _, value := range []string{"widgets", "octo/", "/widgets", "octo/../widgets", "octo/a/b"} {
		if got, err := ParseSlug(value); err == nil {
			t.Errorf("ParseSlug(%q) = %s, want error", value, got)
		}
	}
}

func TestLink_CreatesTargetsAndSymlinks(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}

	specsTarget := filepath.Join(source, "Agents", "Specs", "octo", "widgets")
	superTarget := filepath.Join(source, "Agents", "Superpowers", "octo", "widgets")
	for kind, want := range map[string]struct{ link, target string }{
		"specs":       {filepath.Join(repo, "specs"), specsTarget},
		"superpowers": {filepath.Join(repo, "docs", "superpowers"), superTarget},
	} {
		res := resultFor(t, results, kind)
		if res.Status != StatusLinked {
			t.Errorf("%s status = %s (%s), want %s", kind, res.Status, res.Reason, StatusLinked)
		}
		if res.Link != want.link || res.Target != want.target {
			t.Errorf("%s result = %+v, want link %s target %s", kind, res, want.link, want.target)
		}
		assertSymlink(t, want.link, want.target)
		if info, err := os.Lstat(want.target); err != nil || !info.IsDir() {
			t.Errorf("%s target %s is not a real directory (err = %v)", kind, want.target, err)
		}
	}

	// Writes through the link land in the notizen tree.
	if err := os.MkdirAll(filepath.Join(repo, "specs", "001-feature"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(specsTarget, "001-feature")); err != nil {
		t.Errorf("directory created through the link is missing in the target: %v", err)
	}
}

func TestLink_Idempotent(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	if _, err := Link(source, repo, ""); err != nil {
		t.Fatalf("first Link() error = %v", err)
	}
	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("second Link() error = %v", err)
	}
	for _, r := range results {
		if r.Status != StatusUnchanged {
			t.Errorf("%s status = %s (%s), want %s", r.Kind, r.Status, r.Reason, StatusUnchanged)
		}
	}
}

func TestLink_SpecsNeedsMarker(t *testing.T) {
	repo := initRepo(t, testRemote)
	source := canonical(t, t.TempDir())

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
	if _, err := os.Lstat(filepath.Join(repo, "specs")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("specs must not be created without .specify (err = %v)", err)
	}
	if _, err := os.Lstat(filepath.Join(source, "Agents", "Specs")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Agents/Specs must not be created without .specify (err = %v)", err)
	}
	if res := resultFor(t, results, "superpowers"); res.Status != StatusLinked {
		t.Errorf("superpowers status = %s (%s), want %s", res.Status, res.Reason, StatusLinked)
	}
}

func TestLink_RecreatesMissingTarget(t *testing.T) {
	repo := initRepo(t, testRemote)
	source := canonical(t, t.TempDir())

	if _, err := Link(source, repo, ""); err != nil {
		t.Fatalf("first Link() error = %v", err)
	}
	target := filepath.Join(source, "Agents", "Superpowers", "octo", "widgets")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("second Link() error = %v", err)
	}
	if res := resultFor(t, results, "superpowers"); res.Status != StatusUnchanged {
		t.Errorf("superpowers status = %s (%s), want %s", res.Status, res.Reason, StatusUnchanged)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Errorf("target %s was not recreated (err = %v)", target, err)
	}
}

func TestLink_RelinksSymlinkIntoAgentsTree(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	// A link left over from the flat Agents/Specs/<repo> layout. The old
	// directory is already gone, so the link is dangling.
	old := filepath.Join(source, "Agents", "Specs", "widgets")
	mkdirAll(t, source, "Agents", "Specs")
	link := filepath.Join(repo, "specs")
	if err := os.Symlink(old, link); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusRelinked {
		t.Errorf("specs status = %s (%s), want %s", res.Status, res.Reason, StatusRelinked)
	}
	assertSymlink(t, link, filepath.Join(source, "Agents", "Specs", "octo", "widgets"))
}

func TestLink_SkipsSymlinkToExistingAgentsDirectory(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	// A flat directory that still holds the documents: repointing the link
	// would hide them behind a new, empty directory.
	old := mkdirAll(t, source, "Agents", "Specs", "widgets")
	kept := filepath.Join(mkdirAll(t, old, "001-feature"), "spec.md")
	if err := os.WriteFile(kept, []byte("# spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, "specs")
	if err := os.Symlink(old, link); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	res := resultFor(t, results, "specs")
	if res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
	if !strings.Contains(res.Reason, "still exists") {
		t.Errorf("reason = %q, want it to mention the existing target", res.Reason)
	}
	assertSymlink(t, link, old)
	if _, err := os.Lstat(filepath.Join(source, "Agents", "Specs", "octo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no new target must be created while the old one exists (err = %v)", err)
	}
}

func TestLink_RelinksRelativeSymlinkIntoAgentsTree(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	// Dangling, like the absolute case above, but stored relatively.
	old := filepath.Join(mkdirAll(t, source, "Agents", "Specs"), "widgets")
	rel, err := filepath.Rel(repo, old)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, "specs")
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusRelinked {
		t.Errorf("specs status = %s (%s), want %s", res.Status, res.Reason, StatusRelinked)
	}
	assertSymlink(t, link, filepath.Join(source, "Agents", "Specs", "octo", "widgets"))
}

func TestLink_SkipsForeignSymlink(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	elsewhere := canonical(t, t.TempDir())
	link := filepath.Join(repo, "specs")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
	assertSymlink(t, link, elsewhere)
}

func TestLink_SkipsSymlinkToAgentsRootItself(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	agents := mkdirAll(t, source, "Agents")
	link := filepath.Join(repo, "specs")
	if err := os.Symlink(agents, link); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
	assertSymlink(t, link, agents)
}

func TestLink_SkipsRealDirectory(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	kept := filepath.Join(mkdirAll(t, repo, "specs", "001-feature"), "spec.md")
	if err := os.WriteFile(kept, []byte("# spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	res := resultFor(t, results, "specs")
	if res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
	if !strings.Contains(res.Reason, "real directory") {
		t.Errorf("reason = %q, want it to mention the real directory", res.Reason)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("existing file must be untouched: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(repo, "specs")); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("specs must stay a real directory (err = %v)", err)
	}
	// The other kind is still processed.
	if res := resultFor(t, results, "superpowers"); res.Status != StatusLinked {
		t.Errorf("superpowers status = %s (%s), want %s", res.Status, res.Reason, StatusLinked)
	}
}

func TestLink_SkipsRegularFile(t *testing.T) {
	repo := initRepo(t, testRemote)
	mkdirAll(t, repo, ".specify")
	source := canonical(t, t.TempDir())

	if err := os.WriteFile(filepath.Join(repo, "specs"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "specs"); res.Status != StatusSkipped {
		t.Errorf("specs status = %s, want %s", res.Status, StatusSkipped)
	}
}

func TestLink_SkipsWhenParentIsSymlink(t *testing.T) {
	repo := initRepo(t, testRemote)
	source := canonical(t, t.TempDir())

	elsewhere := canonical(t, t.TempDir())
	if err := os.Symlink(elsewhere, filepath.Join(repo, "docs")); err != nil {
		t.Fatal(err)
	}

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "superpowers"); res.Status != StatusSkipped {
		t.Errorf("superpowers status = %s, want %s", res.Status, StatusSkipped)
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, "superpowers")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nothing must be created behind a symlinked parent (err = %v)", err)
	}
}

func TestLink_NoOriginIsNotApplicable(t *testing.T) {
	repo := initRepo(t, "")
	source := canonical(t, t.TempDir())

	_, err := Link(source, repo, "")
	if !errors.Is(err, ErrNotApplicable) {
		t.Fatalf("Link() error = %v, want ErrNotApplicable", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, "docs")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nothing must be created without a slug (err = %v)", err)
	}
}

func TestLink_LocalRemoteIsNotApplicable(t *testing.T) {
	repo := initRepo(t, "/srv/git/widgets.git")
	source := canonical(t, t.TempDir())

	if _, err := Link(source, repo, ""); !errors.Is(err, ErrNotApplicable) {
		t.Fatalf("Link() error = %v, want ErrNotApplicable", err)
	}
}

func TestLink_NotAGitRepoIsNotApplicable(t *testing.T) {
	// GIT_CEILING_DIRECTORIES keeps git from discovering a repository that
	// happens to contain the temp directory.
	dir := canonical(t, t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	source := canonical(t, t.TempDir())

	if _, err := Link(source, dir, ""); !errors.Is(err, ErrNotApplicable) {
		t.Fatalf("Link() error = %v, want ErrNotApplicable", err)
	}
}

func TestLink_NameOverride(t *testing.T) {
	repo := initRepo(t, "")
	source := canonical(t, t.TempDir())

	results, err := Link(source, repo, "acme/gadgets")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	want := filepath.Join(source, "Agents", "Superpowers", "acme", "gadgets")
	if res := resultFor(t, results, "superpowers"); res.Target != want {
		t.Errorf("target = %s, want %s", res.Target, want)
	}

	if _, err := Link(source, repo, "gadgets"); err == nil || errors.Is(err, ErrNotApplicable) {
		t.Errorf("Link() with an invalid --name must be a hard error, got %v", err)
	}
}

func TestLink_FromSubdirectoryUsesWorkTreeRoot(t *testing.T) {
	repo := initRepo(t, testRemote)
	sub := mkdirAll(t, repo, "pkg", "deep")
	source := canonical(t, t.TempDir())

	results, err := Link(source, sub, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	want := filepath.Join(repo, "docs", "superpowers")
	if res := resultFor(t, results, "superpowers"); res.Link != want {
		t.Errorf("link = %s, want %s", res.Link, want)
	}
}

func TestLink_WorktreesShareTarget(t *testing.T) {
	repo := initRepo(t, testRemote)
	runGit(t, repo, "-c", "user.email=t@t.com", "-c", "user.name=t", "commit", "--allow-empty", "-m", "init")
	worktree := filepath.Join(canonical(t, t.TempDir()), "wt")
	runGit(t, repo, "worktree", "add", "-b", "feature", worktree)
	source := canonical(t, t.TempDir())

	for _, dir := range []string{repo, worktree} {
		if _, err := Link(source, dir, ""); err != nil {
			t.Fatalf("Link(%s) error = %v", dir, err)
		}
	}
	target := filepath.Join(source, "Agents", "Superpowers", "octo", "widgets")
	assertSymlink(t, filepath.Join(repo, "docs", "superpowers"), target)
	assertSymlink(t, filepath.Join(worktree, "docs", "superpowers"), target)
}

func TestLink_ReusesExistingDirectoryCaseInsensitively(t *testing.T) {
	repo := initRepo(t, "https://github.com/OCTO/widgets.git")
	source := canonical(t, t.TempDir())
	existing := mkdirAll(t, source, "Agents", "Superpowers", "octo", "Widgets")

	results, err := Link(source, repo, "")
	if err != nil {
		t.Fatalf("Link() error = %v", err)
	}
	if res := resultFor(t, results, "superpowers"); res.Target != existing {
		t.Errorf("target = %s, want existing %s", res.Target, existing)
	}
}

func TestLink_ErrorsWhenNotizenTreeHasSymlink(t *testing.T) {
	repo := initRepo(t, testRemote)
	source := canonical(t, t.TempDir())

	// e.g. a link left by the removed `notizen superpowers` command, which
	// linked in the opposite direction.
	elsewhere := canonical(t, t.TempDir())
	mkdirAll(t, source, "Agents", "Superpowers")
	if err := os.Symlink(elsewhere, filepath.Join(source, "Agents", "Superpowers", "octo")); err != nil {
		t.Fatal(err)
	}

	_, err := Link(source, repo, "")
	if err == nil || errors.Is(err, ErrNotApplicable) {
		t.Fatalf("Link() error = %v, want a hard error", err)
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, "widgets")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nothing must be created behind the symlink (err = %v)", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, "docs", "superpowers")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no link must be created on error (err = %v)", err)
	}
}

func TestLink_MissingSourceDir(t *testing.T) {
	repo := initRepo(t, testRemote)
	missing := filepath.Join(t.TempDir(), "missing")

	if _, err := Link(missing, repo, ""); err == nil || errors.Is(err, ErrNotApplicable) {
		t.Fatalf("Link() error = %v, want a hard error", err)
	}
}
