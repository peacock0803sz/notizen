// Package repolink provides the filesystem helpers for linking repository
// directories and the notizen source tree: path normalization, symlink-free
// traversal, overlap detection, and safe symlink creation.
//
// The helpers assume notizen is the only writer: the guards protect
// against state that exists before a command runs (dangerous names,
// symlink detours), not against other processes modifying the involved
// trees concurrently.
package repolink

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Action describes what EnsureSymlink did to the link path.
type Action string

const (
	ActionCreated Action = "created"
	ActionSkipped Action = "skipped"
	ActionUpdated Action = "updated"
)

// NormalizeDir resolves path to an absolute, symlink-free, existing
// directory. Callers normalize every root they work with so that symlink
// targets and the physical comparisons in PathsOverlap are stable
// regardless of the working directory or symlinked parents.
func NormalizeDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", resolved)
	}
	return resolved, nil
}

// ResolveUnder inspects base/components... element by element. base must be
// an existing, normalized directory. All components are validated before any
// filesystem access so that an invalid element after a missing one cannot
// slip through. The returned path is always the full candidate
// filepath.Join(base, components...); the boolean reports whether every
// element exists as a real directory. A symlink or regular file anywhere on
// the way is an error, as is any Lstat failure other than "not exist".
func ResolveUnder(base string, components ...string) (string, bool, error) {
	for _, c := range components {
		if c == "" || c == "." || c == ".." || filepath.IsAbs(c) || strings.ContainsRune(c, filepath.Separator) {
			return "", false, fmt.Errorf("invalid path component %q under %s", c, base)
		}
	}
	full := filepath.Join(append([]string{base}, components...)...)
	cursor := base
	for _, c := range components {
		cursor = filepath.Join(cursor, c)
		info, err := os.Lstat(cursor)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return full, false, nil
		}
		if err != nil {
			return "", false, fmt.Errorf("failed to inspect %s: %w", cursor, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", false, fmt.Errorf("%s is a symlink — refusing to traverse it", cursor)
		}
		if !info.IsDir() {
			return "", false, fmt.Errorf("%s is not a directory", cursor)
		}
	}
	return full, true, nil
}

// EnsureSymlink makes linkDir a symlink pointing at target, creating parent
// directories as needed. A missing path is created; a symlink already
// pointing at target is left alone; a symlink pointing elsewhere is replaced
// atomically. A real directory is an error: automatic migration of its
// contents was removed because it cannot be made safe against collisions
// and partial failures.
func EnsureSymlink(linkDir, target string) (Action, error) {
	if err := os.MkdirAll(filepath.Dir(linkDir), 0o755); err != nil {
		return "", fmt.Errorf("failed to create parent directory: %w", err)
	}
	info, err := os.Lstat(linkDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Symlink(target, linkDir); err != nil {
			return "", fmt.Errorf("failed to create symlink: %w", err)
		}
		return ActionCreated, nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to stat path: %w", err)
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		current, err := os.Readlink(linkDir)
		if err != nil {
			return "", err
		}
		if current == target {
			return ActionSkipped, nil
		}
		if err := replaceSymlink(linkDir, target); err != nil {
			return "", err
		}
		return ActionUpdated, nil
	case info.IsDir():
		return "", fmt.Errorf("%s is a real directory — move its contents into %s manually, remove it, then re-run", linkDir, target)
	default:
		return "", fmt.Errorf("%s already exists and is not a symlink", linkDir)
	}
}

// replaceSymlink repoints linkDir by creating a temporary symlink next to it
// and renaming over the old one, so the old link survives a failed creation.
func replaceSymlink(linkDir, target string) error {
	// os.CreateTemp only reserves a unique name here: the file is removed
	// and the name reused for the symlink, which is safe under the
	// package's single-writer assumption.
	tmp, err := os.CreateTemp(filepath.Dir(linkDir), filepath.Base(linkDir)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Remove(tmpName); err != nil {
		return err
	}
	if err := os.Symlink(target, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, linkDir); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// walkedPath is the element-wise Lstat walk of an absolute path.
// infos[i] is the Lstat of the prefix holding i components (infos[0] is the
// filesystem root); only prefixes that are existing real directories are
// walked, so len(infos) == resolved+1. Components at index >= resolved are
// unresolved: missing, or placed at/behind a symlink or regular file.
type walkedPath struct {
	names    []string
	infos    []os.FileInfo
	resolved int
}

func walkPath(path string) (walkedPath, error) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return walkedPath{}, fmt.Errorf("path %q must be absolute", path)
	}
	var w walkedPath
	if clean != string(filepath.Separator) {
		w.names = strings.Split(strings.TrimPrefix(clean, string(filepath.Separator)), string(filepath.Separator))
	}
	rootInfo, err := os.Lstat(string(filepath.Separator))
	if err != nil {
		return walkedPath{}, err
	}
	w.infos = append(w.infos, rootInfo)
	cursor := string(filepath.Separator)
	for _, name := range w.names {
		cursor = filepath.Join(cursor, name)
		info, err := os.Lstat(cursor)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			break
		}
		if err != nil {
			return walkedPath{}, fmt.Errorf("failed to inspect %s: %w", cursor, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			break
		}
		w.infos = append(w.infos, info)
		w.resolved++
	}
	return w, nil
}

// PathsOverlap reports whether the placements of two absolute paths are the
// same or one contains the other. It compares directory-entry positions, not
// symlink resolutions: the walk stops at the first symlink, so a link that
// already points at the other path does not count as overlap, while a link
// placed inside the other path does.
//
// The paths are decomposed into their deepest physically identical ancestor
// (found via os.SameFile across the two walks) plus residual elements. The
// residuals overlap only when one is an element-wise prefix of the other,
// where two existing elements must be the same file, an existing element
// never matches an unresolved one, and two unresolved elements match by
// exact or case-insensitive name. The case-insensitive fallback errs on the
// safe side for filesystems like APFS, where differently-spelled names can
// denote the same entry.
func PathsOverlap(a, b string) (bool, error) {
	wa, err := walkPath(a)
	if err != nil {
		return false, err
	}
	wb, err := walkPath(b)
	if err != nil {
		return false, err
	}

	// The deepest SameFile pair across the two ancestor chains. Both paths
	// are absolute, so at worst the pair is the filesystem root itself.
	ca, cb := -1, -1
	for i := wa.resolved; i >= 0 && ca < 0; i-- {
		for j := wb.resolved; j >= 0; j-- {
			if os.SameFile(wa.infos[i], wb.infos[j]) {
				ca, cb = i, j
				break
			}
		}
	}
	if ca < 0 {
		return false, nil
	}

	n := min(len(wa.names)-ca, len(wb.names)-cb)
	for k := range n {
		pa, pb := ca+k, cb+k
		existsA, existsB := pa < wa.resolved, pb < wb.resolved
		switch {
		case existsA && existsB:
			if !os.SameFile(wa.infos[pa+1], wb.infos[pb+1]) {
				return false, nil
			}
		case existsA != existsB:
			return false, nil
		default:
			na, nb := wa.names[pa], wb.names[pb]
			if na != nb && !strings.EqualFold(na, nb) {
				return false, nil
			}
		}
	}
	return true, nil
}
