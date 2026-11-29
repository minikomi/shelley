//go:build linux

package server

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverEditSites(t *testing.T) {
	proc := t.TempDir()
	if err := os.Mkdir(filepath.Join(proc, "net"), 0755); err != nil {
		t.Fatal(err)
	}
	tcp := "sl local_address rem_address st tx rx tr tm retr uid timeout inode\n" +
		"0: 0100007F:1F90 00000000:0000 0A 0 0 0 0 0 123\n" +
		"1: 0100007F:1F91 00000000:0000 01 0 0 0 0 0 124\n"
	for _, table := range []string{"tcp", "tcp6"} {
		data := ""
		if table == "tcp" {
			data = tcp
		}
		if err := os.WriteFile(filepath.Join(proc, "net", table), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, pid := range []string{"100", "101"} {
		dir := filepath.Join(proc, pid)
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "comm"), []byte("site-server\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/site", filepath.Join(dir, "cwd")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("socket:[123]", filepath.Join(dir, "fd", "3")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("socket:[124]", filepath.Join(dir, "fd", "4")); err != nil {
			t.Fatal(err)
		}
	}
	got, err := discoverEditSitesInProc(proc, os.Geteuid(), 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []editSite{{Port: 8080, Name: "site-server", Cwd: "/site"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	got, err = discoverEditSitesInProc(proc, os.Geteuid()+1, 100)
	if err != nil || len(got) != 0 {
		t.Fatalf("other user: %#v, %v", got, err)
	}
}
