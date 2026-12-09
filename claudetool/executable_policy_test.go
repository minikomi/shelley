package claudetool

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"testing"
	"time"
)

type policyFile struct {
	mode fs.FileMode
	uid  uint32
}

func (f policyFile) Name() string       { return "file" }
func (f policyFile) Size() int64        { return 0 }
func (f policyFile) Mode() fs.FileMode  { return f.mode }
func (f policyFile) ModTime() time.Time { return time.Time{} }
func (f policyFile) IsDir() bool        { return f.mode.IsDir() }
func (f policyFile) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func TestExecutablePolicy(t *testing.T) {
	files := map[string]policyFile{
		"/": {mode: os.ModeDir | 0755}, "/opt": {mode: os.ModeDir | 0755},
		"/opt/tools": {mode: os.ModeDir | 0755}, "/opt/tools/bin": {mode: os.ModeDir | 0755},
		"/opt/tools/bin/tool": {mode: 0755},
	}
	lstat := func(path string) (os.FileInfo, error) {
		f, ok := files[path]
		if !ok {
			return nil, os.ErrNotExist
		}
		return f, nil
	}
	policy, err := newExecutablePolicy("/opt/tools", lstat)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy("/opt/tools/bin/tool"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/opt/tools", "/opt/toolshed/tool", "/opt/tools/../tool", "opt/tools/bin/tool", "/opt/tools/bin/missing"} {
		if err := policy(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, tc := range []struct {
		path string
		file policyFile
	}{
		{"/", policyFile{mode: os.ModeDir | 0777}},
		{"/opt", policyFile{mode: os.ModeSymlink | 0755}},
		{"/opt/tools", policyFile{mode: os.ModeDir | 0755, uid: 1}},
		{"/opt/tools/bin", policyFile{mode: 0755}},
		{"/opt/tools/bin", policyFile{mode: os.ModeDir | 0775}},
		{"/opt/tools/bin/tool", policyFile{mode: 0644}},
		{"/opt/tools/bin/tool", policyFile{mode: os.ModeDir | 0755}},
		{"/opt/tools/bin/tool", policyFile{mode: os.ModeSymlink | 0755}},
		{"/opt/tools/bin/tool", policyFile{mode: os.ModeSetuid | 0755}},
		{"/opt/tools/bin/tool", policyFile{mode: os.ModeSetgid | 0755}},
	} {
		old := files[tc.path]
		files[tc.path] = tc.file
		if err := policy("/opt/tools/bin/tool"); err == nil {
			t.Errorf("accepted %s mode %v uid %d", tc.path, tc.file.mode, tc.file.uid)
		}
		files[tc.path] = old
	}
	files["/opt/tools"] = policyFile{mode: os.ModeDir | 0777}
	if _, err := newExecutablePolicy("/opt/tools", lstat); err == nil {
		t.Error("accepted unprotected configured directory")
	}
}

func TestExecutablePolicyConfiguration(t *testing.T) {
	lstat := func(string) (os.FileInfo, error) { return nil, errors.New("unexpected lstat") }
	policy, err := newExecutablePolicy("", lstat)
	if policy != nil || err != nil {
		t.Fatalf("empty configuration: %v", err)
	}
	for _, path := range []string{"/", "relative", "/opt/../tools", "/opt/tools/"} {
		if _, err := newExecutablePolicy(path, lstat); err == nil {
			t.Errorf("accepted configuration %q", path)
		}
	}
	if _, err := newExecutablePolicy("/opt/tools", lstat); err == nil {
		t.Error("accepted inaccessible directory")
	}
}
