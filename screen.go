package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// screen prints to the terminal, or plainly to a file or another program.
type screen struct {
	out      io.Writer
	terminal bool
	colour   bool
}

func newScreen(out *os.File) *screen {
	terminal := enableColour(out)
	return &screen{out: out, terminal: terminal, colour: terminal && os.Getenv("NO_COLOR") == ""}
}

func (s *screen) paint(code, text string) string {
	if !s.colour {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s *screen) say(format string, args ...any) {
	fmt.Fprintf(s.out, "  "+format+"\n", args...)
}

func (s *screen) good(format string, args ...any) {
	s.say("%s", s.paint("1;32", fmt.Sprintf(format, args...)))
}

func (s *screen) warn(format string, args ...any) {
	s.say("%s", s.paint("1;33", fmt.Sprintf(format, args...)))
}

func (s *screen) end() { fmt.Fprintln(s.out) }

// describe shows all about one use of a port, and how many copies of the
// program use it too.
func (s *screen) describe(u use, copies int) {
	fmt.Fprintln(s.out)
	if u.pid == 0 {
		s.say("%s", s.paint("1", fmt.Sprintf("Port %d is in use.", u.port)))
		return
	}
	s.say("%s", s.paint("1", fmt.Sprintf("Port %d is used by %s", u.port, u.title())))
	if project := u.project(); project != "" {
		s.say("Project   %s", project)
	} else if folder := u.folder; folder != "" && !u.system && folder != filepath.Dir(folder) {
		s.say("Folder    %s", folder)
	}
	if u.command != "" {
		s.say("Command   %s", shorten(u.command, 200))
	}
	if !u.started.IsZero() {
		s.say("Running   for %s", ago(time.Since(u.started)))
	}
	if u.openToNetwork() {
		s.say("Open to   your whole network, unless a firewall blocks it")
	} else {
		s.say("Open to   this computer only")
	}
	if copies > 0 {
		s.say("Process   %d, and %d more that it started", u.pid, copies)
	} else {
		s.say("Process   %d", u.pid)
	}
	fmt.Fprintln(s.out)
}

// list shows all ports: those of projects first, as they are what people
// look for, and those of the system only if asked.
func (s *screen) list(uses []use, all bool) {
	uses, _ = splitCopies(uses)
	var projects, others, system []use
	for _, one := range uses {
		switch {
		case one.system || one.pid == 0:
			system = append(system, one)
		case one.project() != "":
			projects = append(projects, one)
		default:
			others = append(others, one)
		}
	}
	width := len("PROGRAM")
	for _, one := range uses {
		if all || !one.system && one.pid != 0 {
			width = max(width, len([]rune(shorten(one.title(), 40))))
		}
	}
	s.table("Your projects", projects, width)
	s.table("Other programs", others, width)
	if all {
		s.table("The system and other users", system, width)
	}
	if len(projects)+len(others) == 0 && !all {
		fmt.Fprintln(s.out)
		s.say("None of your programs is using a port.")
	}
	fmt.Fprintln(s.out)
	if len(system) > 0 && !all {
		s.say("%s", s.paint("2", fmt.Sprintf("%s of the system or other users left out. See them with -all", plural(len(system), "port"))))
	}
	s.say("%s", s.paint("2", "* open to your whole network, unless a firewall blocks it"))
	fmt.Fprintln(s.out)
}

func (s *screen) table(title string, uses []use, width int) {
	if len(uses) == 0 {
		return
	}
	fmt.Fprintln(s.out)
	s.say("%s", s.paint("1", title))
	for _, one := range uses {
		mark := " "
		if one.openToNetwork() {
			mark = "*"
		}
		name := one.title()
		if one.pid == 0 {
			name = "another user"
		}
		line := fmt.Sprintf("%5d%s  %-*s  %s", one.port, mark, width, shorten(name, 40), shortPath(one.project()))
		s.say("%s", strings.TrimRight(line, " "))
	}
}

func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || path == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok && runtime.GOOS != "windows" {
		return "~/" + rest
	}
	return path
}

func shorten(text string, size int) string {
	if runes := []rune(text); len(runes) > size {
		return string(runes[:size-3]) + "..."
	}
	return text
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour")
	}
	return plural(int(d.Hours()/24), "day")
}

func plural(count int, word string) string {
	if count != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", count, word)
}
