package claudetool

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// NewExecutablePolicy restricts executables to a root-owned, protected directory.
// It checks path metadata, not executable dependencies, and is not a sandbox.
func NewExecutablePolicy(directory string) (func(string) error, error) {
	return newExecutablePolicy(directory, os.Lstat)
}

func newExecutablePolicy(directory string, lstat func(string) (os.FileInfo, error)) (func(string) error, error) {
	if directory == "" {
		return nil, nil
	}
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory || directory == string(filepath.Separator) {
		return nil, fmt.Errorf("executable directory must be a clean absolute non-root path: %q", directory)
	}
	if err := checkExecutablePath(directory, false, lstat); err != nil {
		return nil, fmt.Errorf("executable directory: %w", err)
	}
	return func(path string) error {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !strings.HasPrefix(path, directory+string(filepath.Separator)) {
			return fmt.Errorf("executable path %q is not a clean path strictly beneath %q", path, directory)
		}
		return checkExecutablePath(path, true, lstat)
	}, nil
}

func checkExecutablePath(path string, executable bool, lstat func(string) (os.FileInfo, error)) error {
	parts := strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator))
	current := string(filepath.Separator)
	for i := -1; i < len(parts); i++ {
		if i >= 0 {
			current = filepath.Join(current, parts[i])
		}
		info, err := lstat(current)
		if err != nil {
			return fmt.Errorf("lstat %q: %w", current, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			return fmt.Errorf("%q is not owned by root", current)
		}
		mode := info.Mode()
		if mode&os.ModeSymlink != 0 || mode.Perm()&0022 != 0 {
			return fmt.Errorf("%q is a symlink or writable by group or others", current)
		}
		if executable && i == len(parts)-1 {
			if !mode.IsRegular() || mode.Perm()&0111 == 0 || mode&(os.ModeSetuid|os.ModeSetgid) != 0 {
				return fmt.Errorf("%q is not a regular executable without setuid or setgid", current)
			}
		} else if !mode.IsDir() {
			return fmt.Errorf("%q is not a directory", current)
		}
	}
	return nil
}
