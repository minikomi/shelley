//go:build linux

package server

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

func discoverEditSites() ([]editSite, error) {
	return discoverEditSitesInProc("/proc", os.Geteuid(), os.Getpid())
}

func discoverEditSitesInProc(proc string, uid, self int) ([]editSite, error) {
	sockets := make(map[string]int)
	for _, table := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", table))
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			addr := strings.Split(fields[1], ":")
			if len(addr) != 2 {
				continue
			}
			port, err := strconv.ParseUint(addr[1], 16, 16)
			if err != nil || port == 0 {
				continue
			}
			sockets[fields[9]] = int(port)
		}
		err = scanner.Err()
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	sites := []editSite{}
	seen := make(map[int]bool)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(proc, entry.Name())
		info, err := os.Stat(dir)
		if err != nil {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != uid {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		name, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(dir, "cwd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if err != nil {
				continue
			}
			var inode string
			if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
				inode = strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
			}
			port, ok := sockets[inode]
			if !ok || seen[port] {
				continue
			}
			args, err := os.ReadFile(filepath.Join(dir, "cmdline"))
			if err != nil {
				continue
			}
			root := staticSiteRoot(strings.Split(strings.TrimRight(string(args), "\x00"), "\x00"), cwd)
			if root == "" {
				continue
			}
			seen[port] = true
			sites = append(sites, editSite{Port: port, Name: strings.TrimSpace(string(name)), Cwd: root})
		}
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].Port < sites[j].Port })
	return sites, nil
}

func staticSiteRoot(args []string, cwd string) string {
	if len(args) == 0 {
		return ""
	}
	name := filepath.Base(args[0])
	var flag string
	switch {
	case name == "httpd" || name == "busybox" && len(args) > 1 && args[1] == "httpd":
		flag = "-h"
	case strings.HasPrefix(name, "python") && len(args) > 2 && args[1] == "-m" && args[2] == "http.server":
		flag = "--directory"
	default:
		return ""
	}
	for i, arg := range args {
		if (arg == flag || flag == "--directory" && arg == "-d") && i+1 < len(args) {
			root := args[i+1]
			if filepath.IsAbs(root) {
				cwd = root
			} else {
				cwd = filepath.Join(cwd, root)
			}
		}
	}
	info, err := os.Stat(filepath.Join(cwd, "index.html"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return cwd
}
