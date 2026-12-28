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

// original returns the process that u is a copy of, or u itself. Servers like
// nginx start copies of themselves, that all use the same port.
func (u use) original(uses []use) int {
	for i := 0; i < len(uses); i++ { // no chain is longer than this
		at := slices.IndexFunc(uses, func(one use) bool {
			return one.port == u.port && one.pid == u.parent && one.pid != 0 && one.name == u.name && one.path == u.path
		})
		if at < 0 {
			break
		}
		u = uses[at]
	}
	return u.pid
}

// splitCopies takes the copies of a program apart from the originals.
func splitCopies(uses []use) (originals, copies []use) {
	for _, one := range uses {
		if one.original(uses) == one.pid {
			originals = append(originals, one)
		} else {
			copies = append(copies, one)
		}
	}
	return originals, copies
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
	slashes = regexp.MustCompile(`[/\\]+`)
	// The last node_modules in a path is the one that counts: pnpm has
	// node_modules/.pnpm/vite@5.4.0/node_modules/vite.
	nodePackage  = regexp.MustCompile(`node_modules/(?:[^\s"]*/node_modules/)?(?:\.bin/(?:\.\./)?)?(@[^/\s"]+/[^/\s"]+|[^/\s"]+)`)
	nodeScript   = regexp.MustCompile(`(?i)([^/]+\.[cm]?[jt]sx?)$`)
	pythonScript = regexp.MustCompile(`(?i)([^/]+\.pyw?)$|/(?:bin|scripts)/([^/]+?)(?:\.exe)?$`)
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
	switch {
	case strings.HasPrefix(base, "node"):
		runs = nodeRuns(command)
	case strings.HasPrefix(base, "python"):
		runs = pythonRuns(command)
	case strings.HasPrefix(base, "java"):
		runs = firstMatch(javaArchive, command)
	}
	if runs == "" {
		return p.name
	}
	return p.name + " (" + runs + ")"
}

// nodeRuns finds the package or script that node runs.
func nodeRuns(command string) string {
	args := splitCommand(command)
	if len(args) == 0 {
		return ""
	}
	// Some programs replace their command with a name, like next-server.
	if !strings.Contains(args[0], "/") && !strings.HasPrefix(strings.ToLower(args[0]), "node") {
		return args[0]
	}
	script, option := firstArgument(args[1:], "-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions")
	if option == "-e" || option == "--eval" || option == "-p" || option == "--print" {
		return ""
	}
	if found := firstMatch(nodePackage, script); found != "" {
		return found
	}
	if found := firstMatch(nodeScript, script); found != "" {
		return found
	}
	// A Mac doesn't say where an argument ends, so a path with a space in it
	// looks like two.
	return firstMatch(nodePackage, command)
}

// pythonRuns finds the module or script that Python runs.
func pythonRuns(command string) string {
	args := splitCommand(command)
	if len(args) == 0 {
		return ""
	}
	script, option := firstArgument(args[1:], "-X", "-W")
	switch option {
	case "-m":
		return script
	case "-c":
		return ""
	}
	return firstMatch(pythonScript, script)
}

// firstArgument returns the first argument that isn't an option, and the
// option right before it. It skips the values of the options in withValue.
func firstArgument(args []string, withValue ...string) (argument, option string) {
	for i := 0; i < len(args); i++ {
		switch {
		case !strings.HasPrefix(args[i], "-"):
			return args[i], option
		case slices.Contains(withValue, args[i]):
			i++
			option = ""
		default:
			option = args[i]
		}
	}
	return "", option
}

// firstMatch returns the first group of a pattern that matched something.
func firstMatch(pattern *regexp.Regexp, text string) string {
	for i, group := range pattern.FindStringSubmatch(text) {
		if i > 0 && group != "" {
			return group
		}
	}
	return ""
}
