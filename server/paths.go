package main

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var (
	errBadPath   = errors.New("bad path")
	errProtected = errors.New("protected")
	errSpecial   = errors.New("special file")
)

// kernelDirs are views into the running system, not files. Reading some of them never ends.
var kernelDirs = map[string]bool{"proc": true, "sys": true, "dev": true, "run": true}

func checkPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return ".", nil
	}
	if !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00") || !utf8.ValidString(p) {
		return "", errBadPath
	}
	for _, part := range strings.Split(p, "/") {
		if len(part) > 255 || strings.EqualFold(strings.TrimRight(part, ". "), sysDir) {
			return "", errBadPath
		}
	}
	return p, nil
}

// allowed checks a path once its links are resolved, so a link cannot lead to a hidden place.
func (a *app) allowed(p string) (string, error) {
	first, _, _ := strings.Cut(p, "/")
	if a.whole && kernelDirs[first] {
		return "", errBadPath
	}
	return checkPath(p)
}

// follow resolves every link in p. os.Root refuses absolute links, which servers are full of
// (nginx's sites-enabled, for one), so they are resolved here and must still end inside the root.
func (a *app) follow(p string) (string, error) {
	real, err := filepath.EvalSymlinks(filepath.Join(a.rootDir, filepath.FromSlash(p)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(a.rootDir, real)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errBadPath
	}
	return a.allowed(filepath.ToSlash(rel))
}

// cleanPath checks a slash-separated path and resolves links in its parent folders.
// The last name is left alone, so a link itself can be renamed or deleted.
func (a *app) cleanPath(p string) (string, error) {
	p, err := checkPath(p)
	if err != nil || p == "." {
		return p, err
	}
	dir, rest := path.Dir(p), path.Base(p)
	for dir != "." {
		real, err := a.follow(dir)
		if err == nil {
			return a.allowed(path.Join(real, rest))
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		dir, rest = path.Dir(dir), path.Join(path.Base(dir), rest) // a folder that is still to be made
	}
	return a.allowed(rest)
}

// cleanItem is cleanPath for things that can be moved or deleted: not the root itself.
func (a *app) cleanItem(p string) (string, error) {
	c, err := a.cleanPath(p)
	if err == nil && c == "." {
		err = errBadPath
	}
	return c, err
}

// cleanTarget also resolves the last name: for reading a file or listing a folder.
func (a *app) cleanTarget(p string) (string, error) {
	c, err := checkPath(p)
	if err != nil || c == "." {
		return c, err
	}
	if _, err := a.allowed(c); err != nil {
		return "", err
	}
	return a.follow(c)
}

func cleanName(n string) (string, error) {
	if strings.Contains(n, "/") {
		return "", errBadPath
	}
	c, err := checkPath(n)
	if err == nil && c == "." {
		err = errBadPath
	}
	return c, err
}

func (a *app) cleanAll(ps []string) ([]string, error) {
	if len(ps) == 0 {
		return nil, errBadPath
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		c, err := a.cleanItem(p)
		if err != nil {
			return nil, err
		}
		out[i] = c
	}
	return out, nil
}

func inside(child, parent string) bool {
	return parent == "." || child == parent || strings.HasPrefix(child, parent+"/")
}

// movable refuses to move, rename or delete what the server or this program cannot run without:
// everything directly under / and the folders that hold the trash.
func (a *app) movable(p string) error {
	if inside(a.sys, p) || (a.whole && !strings.Contains(p, "/")) {
		return errProtected
	}
	return nil
}
