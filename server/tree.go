package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

// moveTo renames, or copies and then removes when the two places are on different disks.
func (a *app) moveTo(src, dst string) error {
	err := a.root.Rename(src, dst)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	return a.moveAcross(src, dst)
}

func (a *app) moveAcross(src, dst string) error {
	tmp := path.Join(path.Dir(dst), ".tmp-"+shortID())
	err := a.clone(src, tmp)
	if err == nil {
		err = a.root.Rename(tmp, dst)
	}
	if err != nil {
		_ = a.root.RemoveAll(tmp)
		return err
	}
	return a.root.RemoveAll(src)
}

// clone copies everything exactly: owners, permissions, times and links. It fails rather
// than leave something out, because the original is deleted afterwards.
func (a *app) clone(src, dst string) error {
	type dirMode struct {
		p    string
		info fs.FileInfo
	}
	var dirs []dirMode
	err := fs.WalkDir(a.root.FS(), src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := a.root.Lstat(p)
		if err != nil {
			return err
		}
		to := path.Join(dst, strings.TrimPrefix(strings.TrimPrefix(p, src), "/"))
		switch {
		case info.IsDir():
			dirs = append(dirs, dirMode{to, info})
			return a.root.Mkdir(to, 0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := a.root.Readlink(p)
			if err != nil {
				return err
			}
			if err := a.root.Symlink(target, to); err != nil {
				return err
			}
			return a.keepOwner(to, info)
		case info.Mode().IsRegular():
			if err := a.copyFile(p, to, 0o600); err != nil {
				return err
			}
			return a.keepAll(to, info)
		}
		return errSpecial
	})
	for i := len(dirs) - 1; i >= 0 && err == nil; i-- { // inside out, so times survive
		err = a.keepAll(dirs[i].p, dirs[i].info)
	}
	return err
}

func (a *app) keepOwner(p string, info fs.FileInfo) error {
	if uid, gid, ok := ownerOf(info); ok && isRoot() {
		return a.root.Lchown(p, uid, gid)
	}
	return nil
}

func (a *app) keepAll(p string, info fs.FileInfo) error {
	if err := a.keepOwner(p, info); err != nil {
		return err
	}
	if err := a.root.Chmod(p, info.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		return err
	}
	return a.root.Chtimes(p, info.ModTime(), info.ModTime())
}

// adopt gives something new the owner of the folder it will be placed in, so a file added
// to a site belongs to that site's user and not to root.
func (a *app) adopt(p, folder string) error {
	if !isRoot() {
		return nil
	}
	info, err := a.root.Stat(folder)
	if err != nil {
		return err
	}
	return fs.WalkDir(a.root.FS(), p, func(q string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return a.keepOwner(q, info)
	})
}

// makeDirs is MkdirAll where each new folder gets its parent's owner.
func (a *app) makeDirs(p string) error {
	if p == "." {
		return nil
	}
	if st, err := a.root.Stat(p); err == nil {
		if !st.IsDir() {
			return fs.ErrExist
		}
		return nil
	}
	if err := a.makeDirs(path.Dir(p)); err != nil {
		return err
	}
	if err := a.root.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return a.adopt(p, path.Dir(p))
}

// openRegular never opens a pipe or device, which could block forever.
func (a *app) openRegular(p string) (*os.File, fs.FileInfo, error) {
	st, err := a.root.Stat(p)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, errSpecial
	}
	f, err := a.root.Open(p)
	if err != nil {
		return nil, nil, err
	}
	if st, err = f.Stat(); err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, st, nil
}
