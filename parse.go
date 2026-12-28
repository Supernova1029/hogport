package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// This file reads what the systems report as text. It is kept apart from
// system_*.go so that it can be tested on any system.

// output runs a command and returns what it printed, even if it failed.
func output(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text, _ := exec.CommandContext(ctx, name, args...).Output()
	return string(text)
}

// parseProcNet reads /proc/net/tcp or tcp6. It returns the listening sockets
// by their inode, the number that also shows up in the files of a process.
func parseProcNet(text string) map[string]listener {
	const listening = "0A"
	found := map[string]listener{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || fields[3] != listening {
			continue
		}
		host, port, ok := strings.Cut(fields[1], ":")
		number, err := strconv.ParseUint(port, 16, 16)
		address, valid := parseHexAddress(host)
		if ok && err == nil && valid {
			found[fields[9]] = listener{port: int(number), address: address}
		}
	}
	return found
}

// parseHexAddress reads an address written as groups of four bytes, each in
// the computer's own byte order.
func parseHexAddress(text string) (netip.Addr, bool) {
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw)%4 != 0 {
		return netip.Addr{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(raw[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	return netip.AddrFromSlice(raw)
}

// parseStat reads /proc/<pid>/stat: the parent, and the start time in clock
// ticks since the computer started. The name in it can contain anything, even
// spaces and brackets, so the fields are counted from the last bracket.
func parseStat(text string) (parent int, ticks int64) {
	_, rest, ok := cutLast(text, ")")
	fields := strings.Fields(rest)
	if !ok || len(fields) < 20 {
		return 0, 0
	}
	parent, _ = strconv.Atoi(fields[1])
	ticks, _ = strconv.ParseInt(fields[19], 10, 64)
	return parent, ticks
}

func cutLast(text, separator string) (before, after string, found bool) {
	if i := strings.LastIndex(text, separator); i >= 0 {
		return text[:i], text[i+len(separator):], true
	}
	return text, "", false
}

// parseLsof reads "lsof -F pn": a line for each process, that starts with p,
// followed by a line for each of its ports, that starts with n.
func parseLsof(text string) []listener {
	var found []listener
	pid := 0
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			host, port, ok := cutLast(line[1:], ":")
			number, err := strconv.ParseUint(port, 10, 16)
			if !ok || err != nil {
				continue
			}
			address, err := netip.ParseAddr(strings.Trim(host, "[]"))
			if err != nil {
				address = netip.IPv4Unspecified() // written as *
			}
			found = append(found, listener{port: int(number), address: address, pid: pid})
		}
	}
	return found
}

// parsePs reads "ps -o ppid=,lstart=,comm=".
func parsePs(text string) (parent int, started time.Time, path string) {
	fields := strings.Fields(text)
	if len(fields) < 7 {
		return 0, time.Time{}, ""
	}
	parent, _ = strconv.Atoi(fields[0])
	started, _ = time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(fields[1:6], " "), time.Local)
	// The path can contain spaces, so take all that is left.
	_, path, _ = strings.Cut(text, " "+fields[5]+" ")
	return parent, started, strings.TrimSpace(path)
}

// parseReserved looks for a port in the output of "netsh interface ipv4 show
// excludedportrange". The words in it are translated, the numbers aren't.
func parseReserved(text string, port int) (from, to int, found bool) {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		first, err1 := strconv.Atoi(fields[0])
		last, err2 := strconv.Atoi(fields[1])
		if err1 == nil && err2 == nil && first <= port && port <= last {
			return first, last, true
		}
	}
	return 0, 0, false
}

// containerOn returns the name of the Docker container that uses a port.
func containerOn(port int) string {
	if _, err := exec.LookPath("docker"); err != nil {
		return ""
	}
	text := output("docker", "ps", "--filter", "publish="+strconv.Itoa(port), "--format", "{{.Names}}")
	name, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(name)
}

// splitCommand splits a command into its arguments. Quotes keep an argument
// with spaces together.
func splitCommand(command string) []string {
	var args []string
	var arg strings.Builder
	quoted, started := false, false
	for _, r := range command {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case r == ' ' && !quoted:
			if started {
				args = append(args, arg.String())
			}
			arg.Reset()
			started = false
		default:
			arg.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, arg.String())
	}
	return args
}

// joinCommand is the opposite of splitCommand.
func joinCommand(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		if quoted[i] = arg; arg == "" || strings.ContainsAny(arg, " \t\r\n") {
			quoted[i] = `"` + arg + `"`
		}
	}
	return strings.Join(quoted, " ")
}

// parseCgroup reads /proc/<pid>/cgroup, and returns the service of systemd
// that a process belongs to. Only services of the system count: a terminal can
// be a service of the user, and then all that runs in it would look like one.
func parseCgroup(text string) string {
	for _, line := range strings.Split(text, "\n") {
		_, path, _ := cutLast(strings.TrimSpace(line), ":")
		if !strings.HasPrefix(path, "/system.slice/") {
			continue
		}
		_, unit, _ := cutLast(path, "/")
		if name, ok := strings.CutSuffix(unit, ".service"); ok {
			return name
		}
	}
	return ""
}

// programIn takes the program out of the command of a Windows service. A path
// with spaces should be in quotes, but often isn't.
func programIn(command string) string {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		path, _, _ := strings.Cut(command[1:], `"`)
		return path
	}
	if i := strings.Index(strings.ToLower(command), ".exe"); i >= 0 {
		return command[:i+len(".exe")]
	}
	path, _, _ := strings.Cut(command, " ")
	return path
}
