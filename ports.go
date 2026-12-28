package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// listener is a port that something waits for connections on.
type listener struct {
	port    int
	address netip.Addr
	pid     int // 0 if the system doesn't say
}

// process is what is known about a program. Fields are empty if the system
// keeps them from us, as it does for programs of other users.
type process struct {
	pid, parent int
	name        string
	path        string // of the program itself
	folder      string // that it was started in
	command     string
	started     time.Time
	system      bool // part of the operating system
}

// use is one program using one port.
type use struct {
	port      int
	addresses []netip.Addr
	process
}

// portsInUse lists who uses what, sorted by port.
func portsInUse() ([]use, error) {
	found, err := listeners()
	if err != nil {
		return nil, err
	}
	return identify(found), nil
}

// usersOf lists who uses one port. It leaves the other programs alone, as
// looking them all up takes seconds on a Mac.
func usersOf(port int) ([]use, error) {
	found, err := listeners()
	if err != nil {
		return nil, err
	}
	return identify(slices.DeleteFunc(found, func(one listener) bool { return one.port != port })), nil
}

func identify(found []listener) []use {
	uses := group(found)
	known := map[int]process{}
	for i := range uses {
		pid := uses[i].pid
		if pid == 0 {
			continue
		}
		if _, ok := known[pid]; !ok {
			known[pid] = clean(inspect(pid))
		}
		uses[i].process = known[pid]
	}
	return uses
}

// group joins the listeners of one program on one port. Most programs listen
// on IPv4 and IPv6 separately.
func group(found []listener) []use {
	type key struct{ port, pid int }
	at := map[key]int{}
	var uses []use
	for _, one := range found {
		k := key{one.port, one.pid}
		i, ok := at[k]
		if !ok {
			i = len(uses)
			at[k] = i
			uses = append(uses, use{port: one.port, process: process{pid: one.pid}})
		}
		uses[i].addresses = append(uses[i].addresses, one.address)
	}
	sort.SliceStable(uses, func(i, j int) bool {
		if uses[i].port != uses[j].port {
			return uses[i].port < uses[j].port
		}
		return uses[i].pid < uses[j].pid
	})
	return uses
}

// openToNetwork reports whether other computers can try to connect.
func (u use) openToNetwork() bool {
	for _, address := range u.addresses {
		if !address.Unmap().IsLoopback() {
			return true
		}
	}
	return false
}

// clean removes control characters. A program chooses its own name and
// command, and could use them to mess with the terminal.
func clean(p process) process {
	for _, text := range []*string{&p.name, &p.path, &p.folder, &p.command} {
		*text = strings.TrimSpace(strings.Map(func(r rune) rune {
			switch {
			case r == '\t' || r == '\n' || r == '\r':
				return ' '
			case r < ' ' || r >= 0x7F && r < 0xA0 || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069:
				return -1
			}
			return r
		}, *text))
	}
	p.command = strings.Join(strings.Fields(p.command), " ")
	return p
}

// same reports whether two processes are one and the same. The number alone
// doesn't say so, because it is used again after a program ends. The start
// time isn't exact on every system.
func (p process) same(other process) bool {
	return p.pid == other.pid && p.started.Sub(other.started).Abs() < 2*time.Second
}

// projectFiles are files that sit in the main folder of a project.
var projectFiles = []string{
	"package.json", ".git", "go.mod", "pyproject.toml", "requirements.txt", "manage.py", "Cargo.toml",
	"pom.xml", "build.gradle", "build.gradle.kts", "composer.json", "Gemfile", "deno.json", "mix.exs",
}

// projectOf looks for a project in a folder and the folders around it. It
// stops at the home folder, where such files mean nothing.
func projectOf(folder string) string {
	home, _ := os.UserHomeDir()
	for folder != "" && folder != home && folder != filepath.Dir(folder) {
		for _, name := range projectFiles {
			if _, err := os.Stat(filepath.Join(folder, name)); err == nil {
				return folder
			}
		}
		folder = filepath.Dir(folder)
	}
	return ""
}

func (p process) project() string {
	if p.system {
		return ""
	}
	return projectOf(p.folder)
}

var (
	slashes      = regexp.MustCompile(`[/\\]+`)
	nodePackage  = regexp.MustCompile(`node_modules/(?:\.bin/(?:\.\./)?)?(@[^/\s"]+/[^/\s"]+|[^/\s"]+)`)
	pythonModule = regexp.MustCompile(`\s-m\s+([\w.]+)`)
	javaArchive  = regexp.MustCompile(`([^/\s"]+\.jar)\b`)
)

// title is the name, with what it runs if that says more: node says little,
// but node (vite) says a lot.
func (p process) title() string {
	if p.name == "" {
		return "unknown"
	}
	base := strings.ToLower(p.name)
	runs := ""
	command := slashes.ReplaceAllString(p.command, "/")
	pick := func(pattern *regexp.Regexp) {
		if match := pattern.FindStringSubmatch(command); match != nil {
			runs = match[1]
		}
	}
	switch {
	case strings.HasPrefix(base, "node"):
		pick(nodePackage)
	case strings.HasPrefix(base, "python"):
		pick(pythonModule)
	case strings.HasPrefix(base, "java"):
		pick(javaArchive)
	}
	if runs == "" {
		return p.name
	}
	return p.name + " (" + runs + ")"
}
