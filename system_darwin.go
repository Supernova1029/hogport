package main

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func listeners() ([]listener, error) {
	if _, err := exec.LookPath("lsof"); err != nil {
		return nil, err
	}
	return parseLsof(output("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pn")), nil
}

func inspect(pid int) process {
	p := process{pid: pid}
	if pid <= 0 {
		return p
	}
	id := strconv.Itoa(pid)
	p.parent, p.started, p.path = parsePs(output("env", "LC_ALL=C", "ps", "-p", id, "-o", "ppid=", "-o", "lstart=", "-o", "comm="))
	if p.path != "" {
		p.name = filepath.Base(p.path)
	}
	p.command = output("ps", "-p", id, "-ww", "-o", "command=")
	for _, line := range strings.Split(output("lsof", "-a", "-p", id, "-d", "cwd", "-F", "n"), "\n") {
		if strings.HasPrefix(line, "n/") {
			p.folder = line[1:]
		}
	}
	p.system = pid == 1
	for _, folder := range []string{"/System/", "/usr/libexec/", "/usr/sbin/", "/sbin/"} {
		p.system = p.system || strings.HasPrefix(p.path, folder)
	}
	return p
}

func serviceOf(process) string { return "" }

func reservedRange(int) (from, to int, found bool) { return 0, 0, false }
