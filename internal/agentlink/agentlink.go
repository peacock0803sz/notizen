// Package agentlink keeps agent-generated documents inside the notizen
// source tree while agents keep writing to their usual paths in a
// repository.
//
// For every supported kind the real directory lives at
// <source>/Agents/<Category>/<owner>/<repo>/ and the repository gets a
// symlink pointing at it (specs/ for spec-kit, docs/superpowers/ for
// superpowers). Keeping the real directory in notizen means every worktree
// of a repository shares the same documents and they are committed with
// the rest of the source tree.
//
// Link is meant to run unattended (e.g. from an agent session-start hook)
// in arbitrary repositories. Anything it does not own is therefore left
// untouched and reported as skipped instead of failing: real directories,
// symlinks pointing outside the notizen Agents tree or at a directory that
// still exists, and repositories without a usable origin remote. Like repolink, it assumes notizen is the
// only writer of the paths involved.
package agentlink

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/peacock0803sz/notizen/internal/repolink"
)

// Kind describes one family of agent documents.
type Kind struct {
	// Name identifies the kind in results and messages.
	Name string
	// Category is the directory under <source>/Agents holding the documents.
	Category string
	// RepoPath is the path, relative to the repository root, that the agent
	// writes to. Its last element becomes the symlink.
	RepoPath []string
	// Marker, when set, is a directory in the repository root that must
	// exist for the kind to apply. It keeps links out of repositories that
	// do not use the tool at all.
	Marker string
}

// Kinds lists the supported document kinds in processing order.
var Kinds = []Kind{
	{Name: "specs", Category: "Specs", RepoPath: []string{"specs"}, Marker: ".specify"},
	{Name: "superpowers", Category: "Superpowers", RepoPath: []string{"docs", "superpowers"}},
}

// Status describes what Link did for one kind.
type Status string

const (
	// StatusLinked means a new symlink was created.
	StatusLinked Status = "linked"
	// StatusRelinked means a dangling symlink into the Agents tree was
	// repointed.
	StatusRelinked Status = "relinked"
	// StatusUnchanged means the symlink already pointed at the target.
	StatusUnchanged Status = "unchanged"
	// StatusSkipped means nothing was changed; Reason says why.
	StatusSkipped Status = "skipped"
)

// Result reports the outcome for one kind.
type Result struct {
	Kind   string
	Status Status
	// Link is the symlink path inside the repository.
	Link string
	// Target is the directory inside the notizen source tree.
	Target string
	// Reason explains a StatusSkipped result.
	Reason string
}

// ErrNotApplicable reports that the path cannot be linked at all: it is not
// inside a git work tree, or no owner/repo can be derived from its origin
// remote. Hook callers treat it as a no-op rather than a failure.
var ErrNotApplicable = errors.New("not a linkable repository")

// Slug is the owner/repo pair that locates a repository's documents under
// each category directory.
type Slug struct {
	Owner string
	Name  string
}

func (s Slug) String() string { return s.Owner + "/" + s.Name }

// ParseSlug parses an explicit "owner/repo" value.
func ParseSlug(value string) (Slug, error) {
	owner, name, ok := strings.Cut(value, "/")
	if !ok {
		return Slug{}, fmt.Errorf("invalid name %q — expected owner/repo", value)
	}
	return newSlug(owner, name)
}

// ParseRemoteURL derives the slug from a git remote URL. URL remotes
// (https://host/owner/repo.git, ssh://git@host:2222/owner/repo.git) and
// scp-like remotes (git@host:owner/repo.git) are supported; a trailing
// slash and a .git suffix are ignored. For nested paths the last two
// elements are used. Local path remotes carry no owner and are rejected.
func ParseRemoteURL(raw string) (Slug, error) {
	s := strings.TrimSpace(raw)
	var path string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return Slug{}, fmt.Errorf("invalid remote URL %q: %w", s, err)
		}
		if u.Scheme == "file" {
			return Slug{}, fmt.Errorf("remote %q is a local path", s)
		}
		path = u.Path
	case isSCPLike(s):
		path = s[strings.Index(s, ":")+1:]
	default:
		return Slug{}, fmt.Errorf("remote %q is a local path", s)
	}
	path = strings.TrimSuffix(strings.TrimRight(path, "/"), ".git")
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	if len(parts) < 2 {
		return Slug{}, fmt.Errorf("remote %q has no owner/repo path", s)
	}
	return newSlug(parts[len(parts)-2], parts[len(parts)-1])
}

// isSCPLike reports whether s has the [user@]host:path form, i.e. a colon
// that appears before any slash.
func isSCPLike(s string) bool {
	colon := strings.Index(s, ":")
	if colon <= 0 {
		return false
	}
	return !strings.Contains(s[:colon], "/")
}

func newSlug(owner, name string) (Slug, error) {
	for _, c := range []string{owner, name} {
		if c == "" || c == "." || c == ".." || strings.ContainsAny(c, `/\`) {
			return Slug{}, fmt.Errorf("invalid owner/repo %q", owner+"/"+name)
		}
	}
	return Slug{Owner: owner, Name: name}, nil
}

// Link makes sure every applicable kind of repoPath's repository is a
// symlink into sourceDir/Agents/<Category>/<owner>/<repo>/, creating the
// target directory when it is missing. repoPath may be any directory inside
// a git work tree; links are placed in that work tree's root, so each
// worktree of a repository gets its own link to the shared target.
//
// A non-empty nameOverride ("owner/repo") replaces the slug derived from
// the origin remote. Situations Link refuses to touch are reported as
// StatusSkipped results; the returned error is reserved for invalid
// arguments, ErrNotApplicable, and I/O failures. Results gathered before an
// error are returned alongside it.
func Link(sourceDir, repoPath, nameOverride string) ([]Result, error) {
	source, err := repolink.NormalizeDir(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("source directory not found: %s: %w", sourceDir, err)
	}
	root, err := repoRoot(repoPath)
	if err != nil {
		return nil, err
	}
	slug, err := resolveSlug(root, nameOverride)
	if err != nil {
		return nil, err
	}
	agents, _, err := repolink.ResolveUnder(source, "Agents")
	if err != nil {
		return nil, err
	}

	results := make([]Result, 0, len(Kinds))
	for _, kind := range Kinds {
		res, err := linkKind(agents, root, slug, kind)
		if err != nil {
			return results, fmt.Errorf("%s: %w", kind.Name, err)
		}
		results = append(results, res)
	}
	return results, nil
}

func linkKind(agents, root string, slug Slug, kind Kind) (Result, error) {
	res := Result{Kind: kind.Name}
	skip := func(format string, args ...any) (Result, error) {
		res.Status = StatusSkipped
		res.Reason = fmt.Sprintf(format, args...)
		return res, nil
	}

	if kind.Marker != "" {
		info, err := os.Stat(filepath.Join(root, kind.Marker))
		if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
			return skip("%s directory not found in %s", kind.Marker, root)
		}
		if err != nil {
			return res, err
		}
	}

	// The repository is not ours: a symlink or file on the way to the link
	// is somebody else's decision, so it is a skip rather than a failure.
	parents := kind.RepoPath[:len(kind.RepoPath)-1]
	parent, _, err := repolink.ResolveUnder(root, parents...)
	if err != nil {
		return skip("%v", err)
	}
	link := filepath.Join(parent, kind.RepoPath[len(kind.RepoPath)-1])
	res.Link = link

	// The notizen tree is ours: a symlink or file where a directory is
	// expected is a real error that needs attention.
	categoryDir, _, err := repolink.ResolveUnder(agents, kind.Category)
	if err != nil {
		return res, err
	}
	owner := existingName(categoryDir, slug.Owner)
	name := existingName(filepath.Join(categoryDir, owner), slug.Name)
	target, _, err := repolink.ResolveUnder(agents, kind.Category, owner, name)
	if err != nil {
		return res, err
	}
	res.Target = target

	status := StatusLinked
	info, err := os.Lstat(link)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return res, err
	case info.Mode()&os.ModeSymlink != 0:
		current, err := os.Readlink(link)
		if err != nil {
			return res, err
		}
		switch {
		case current == target:
			status = StatusUnchanged
		case !pointsInto(agents, link, current):
			return skip("%s is a symlink to %s, which is outside %s", link, current, agents)
		default:
			// Only a dangling link is repointed. While the old target
			// exists it may still hold the documents (e.g. a flat
			// Agents/<Category>/<repo> directory that has not been
			// migrated yet); repointing would hide them behind a new,
			// empty directory.
			if _, err := os.Stat(link); err == nil {
				return skip("%s points at %s, which still exists — move it to %s (see scripts/migrate-agents-layout.sh)", link, current, target)
			} else if !errors.Is(err, os.ErrNotExist) {
				return res, err
			}
			status = StatusRelinked
		}
	case info.IsDir():
		return skip("%s is a real directory — move its contents into %s and remove it to link", link, target)
	default:
		return skip("%s exists and is not a directory", link)
	}

	if status != StatusUnchanged {
		overlap, err := repolink.PathsOverlap(link, target)
		if err != nil {
			return res, err
		}
		if overlap {
			return skip("link %s and target %s overlap", link, target)
		}
	}

	if err := os.MkdirAll(target, 0o755); err != nil {
		return res, fmt.Errorf("failed to create %s: %w", target, err)
	}
	if status != StatusUnchanged {
		if _, err := repolink.EnsureSymlink(link, target); err != nil {
			return res, err
		}
	}
	res.Status = status
	return res, nil
}

// repoRoot returns the normalized root of the git work tree containing path.
func repoRoot(path string) (string, error) {
	if path == "" {
		return "", errors.New("repo path must not be empty")
	}
	dir, err := repolink.NormalizeDir(path)
	if err != nil {
		return "", fmt.Errorf("repo path not found: %s: %w", path, err)
	}
	out, err := gitOutput(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%w: %s is not inside a git work tree", ErrNotApplicable, dir)
	}
	return repolink.NormalizeDir(out)
}

func resolveSlug(root, nameOverride string) (Slug, error) {
	if nameOverride != "" {
		return ParseSlug(nameOverride)
	}
	out, err := gitOutput(root, "remote", "get-url", "origin")
	if err != nil {
		return Slug{}, fmt.Errorf("%w: %s has no origin remote — use --name owner/repo", ErrNotApplicable, root)
	}
	slug, err := ParseRemoteURL(out)
	if err != nil {
		return Slug{}, fmt.Errorf("%w: %v — use --name owner/repo", ErrNotApplicable, err)
	}
	return slug, nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// existingName returns the entry of dir that matches name, preferring an
// exact match over a case-insensitive one, and name itself when there is
// none. Hosting services treat owner and repository names
// case-insensitively, so a remote spelled differently must reuse the
// existing directory: a second spelling would be a separate directory on
// Linux but the same one on case-insensitive filesystems sharing the tree.
func existingName(dir, name string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return name
	}
	folded := ""
	for _, e := range entries {
		if e.Name() == name {
			return name
		}
		if folded == "" && strings.EqualFold(e.Name(), name) {
			folded = e.Name()
		}
	}
	if folded != "" {
		return folded
	}
	return name
}

// pointsInto reports whether the symlink at link, whose stored target is
// current, points below dir. dir must be normalized. The target may be
// dangling (e.g. after the tree was reorganized), so only its deepest
// existing ancestor is resolved physically and the rest is compared
// lexically.
func pointsInto(dir, link, current string) bool {
	path := current
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(link), path)
	}
	path = filepath.Clean(path)

	rest := ""
	for cursor := path; ; {
		if resolved, err := filepath.EvalSymlinks(cursor); err == nil {
			path = filepath.Join(resolved, rest)
			break
		}
		parent := filepath.Dir(cursor)
		if parent == cursor {
			break
		}
		rest = filepath.Join(filepath.Base(cursor), rest)
		cursor = parent
	}

	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
