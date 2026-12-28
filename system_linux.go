package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func listeners() ([]listener, error) {
	sockets := map[string]listener{}
	var failed error
	for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		text, err := os.ReadFile(name)
		if err != nil && name == "/proc/net/tcp" {
			failed = err // without IPv6 there is no tcp6, which is fine
		}
		for inode, one := range parseProcNet(string(text)) {
			sockets[inode] = one
		}
	}
	if failed != nil {
		return nil, failed
	}

	var found []listener
	owned := map[string]bool{}
	files, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, file := range files {
		link, err := os.Readlink(file)
		if err != nil || !strings.HasPrefix(link, "socket:[") {
			continue
		}
		inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
		one, ok := sockets[inode]
		if !ok {
			continue
		}
		one.pid, _ = strconv.Atoi(strings.Split(file, "/")[2])
		// A program can hold one socket under several numbers.
		if key := fmt.Sprint(inode, " ", one.pid); !owned[key] {
			owned[key], owned[inode] = true, true
			found = append(found, one)
		}
	}
	for inode, one := range sockets {
		if !owned[inode] {
			found = append(found, one) // of another user
		}
	}
	return found, nil
}

func inspect(pid int) process {
	p := process{pid: pid}
	if pid <= 0 {
		return p
	}
	proc := "/proc/" + strconv.Itoa(pid)
	stat, _ := os.ReadFile(proc + "/stat")
	var ticks int64
	p.parent, ticks = parseStat(string(stat))
	p.started = bootTime().Add(time.Duration(ticks) * time.Second / 100)
	comm, _ := os.ReadFile(proc + "/comm")
	p.name = strings.TrimSpace(string(comm))
	if path, err := os.Readlink(proc + "/exe"); err == nil {
		p.path = strings.TrimSuffix(path, " (deleted)")
		p.name = filepath.Base(p.path)
	}
	p.folder, _ = os.Readlink(proc + "/cwd")
	command, _ := os.ReadFile(proc + "/cmdline")
	if text := strings.TrimRight(string(command), "\x00"); strings.Contains(text, "\x00") {
		p.command = joinCommand(strings.Split(text, "\x00"))
	} else {
		p.command = text // one argument, or a name that the program chose
	}
	p.system = pid == 1
	for _, folder := range []string{"/usr/sbin/", "/sbin/", "/usr/lib/systemd/", "/lib/systemd/"} {
		p.system = p.system || strings.HasPrefix(p.path, folder)
	}
	return p
}

// serviceOf returns the service of systemd that a program is, if it is one.
func serviceOf(p process) string {
	text, _ := os.ReadFile("/proc/" + strconv.Itoa(p.pid) + "/cgroup")
	name := parseCgroup(string(text))
	if name == "" || p.path == "" {
		return ""
	}
	// A service can also start other programs, like a shell for its user.
	// It is the service itself if systemd started it, or a copy of it.
	for p.parent > 1 {
		parent := inspect(p.parent)
		if parent.path != p.path {
			return ""
		}
		p = parent
	}
	return name
}

func bootTime() time.Time {
	text, _ := os.ReadFile("/proc/stat")
	_, after, _ := strings.Cut(string(text), "\nbtime ")
	line, _, _ := strings.Cut(after, "\n")
	seconds, _ := strconv.ParseInt(line, 10, 64)
	return time.Unix(seconds, 0)
}

func reservedRange(int) (from, to int, found bool) { return 0, 0, false }
