package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
)

var (
	errGone    = errors.New("it has already stopped")
	errDenied  = errors.New("not allowed")
	stopWait   = 5 * time.Second // for a program to close its port
	returnWait = time.Second     // for something to start it again
)

// showPort shows who uses a port. It stops them if stop is set, or if ask is
// set and answers yes. It returns the exit code.
func showPort(s *screen, port int, stop bool, ask func(string) bool) int {
	uses, err := usersOf(port)
	if err != nil {
		s.say("Couldn't read the ports in use: %v", err)
		return 2
	}
	defer s.end()
	if len(uses) == 0 {
		s.end()
		if from, to, reserved := reservedRange(port); reserved {
			s.warn("No program uses port %d, but Windows has reserved it.", port)
			s.say("Windows keeps %d to %d for itself, often for Hyper-V, WSL or Docker, so", from, to)
			s.say("programs get an \"access denied\" error. Use another port, or restart the")
			s.say("computer: the reserved ports often change.")
			return 1
		}
		s.good("Port %d is free.", port)
		return 0
	}

	code := 0
	left := map[int]bool{} // programs that weren't stopped
	originals, copies := splitCopies(uses)
	for i, one := range append(originals, copies...) {
		count := 0
		if i < len(originals) {
			for _, other := range copies {
				if other.original(uses) == one.pid {
					count++
				}
			}
		} else if left[one.original(uses)] || waitClosed(one, 0) {
			continue // copies normally stop together with the original
		}
		s.describe(one, count)
		if reason, advice := handsOff(one, serviceOf(one.process)); reason != "" {
			s.say("%s", reason)
			for _, line := range advice {
				s.say("%s", line)
			}
			left[one.pid] = true
			continue
		}
		if !stop && ask == nil {
			s.say("To stop it: hogport -stop %d", port)
			left[one.pid] = true
			continue
		}
		if !stop && !ask("Stop it?") || !stopUse(s, one, uses, stop, ask) {
			left[one.pid] = true
		}
	}
	if len(left) > 0 {
		code = 1
	}
	if now, err := usersOf(port); err != nil || len(now) > 0 {
		code = 1
	}
	return code
}

// stopUse stops a program and makes sure that it stays away. The programs that
// had the port before are needed to recognise a new one.
func stopUse(s *screen, u use, before []use, force bool, ask func(string) bool) bool {
	err := terminate(u.process, false)
	if err == nil && !waitClosed(u, stopWait) {
		if !force && (ask == nil || !ask("It is still running. Force it to stop?")) {
			return false
		}
		if err = terminate(u.process, true); err == nil && !waitClosed(u, stopWait) {
			err = errors.New("it doesn't react")
		}
	}
	switch {
	case errors.Is(err, errDenied):
		s.warn("You aren't allowed to stop %s.", u.name)
		if runtime.GOOS == "windows" {
			s.say("Try again in a terminal that you opened with \"Run as administrator\".")
		} else {
			s.say("Try again with sudo: sudo hogport %d", u.port)
		}
		return false
	case err != nil && !errors.Is(err, errGone):
		s.warn("Couldn't stop %s: %v.", u.name, err)
		return false
	}

	// Tools like nodemon start a program again when it stops.
	time.Sleep(returnWait)
	now, _ := usersOf(u.port)
	for _, one := range now {
		if one.same(u.process) {
			s.warn("%s is still using the port.", u.name)
			return false
		}
		if isNew(one, before) {
			s.warn("%s stopped, but %s took port %d right after.", u.name, one.title(), u.port)
			for _, line := range restartAdvice(one.process, clean(inspect(one.parent))) {
				s.say("%s", line)
			}
			return false
		}
	}
	if len(now) > 0 {
		s.good("Stopped %s. Another program still uses port %d.", u.name, u.port)
		return true
	}
	s.good("Stopped. Port %d is free.", u.port)
	return true
}

// restartAdvice says how to stop a program that was started again by parent.
func restartAdvice(p, parent process) []string {
	switch {
	case parent.name == "" || parent.started.After(p.started.Add(2*time.Second)):
		// The parent has ended. If it seems to be younger than its child, its
		// number was given to another program.
		return nil
	case parent.system && runtime.GOOS == "linux":
		return []string{"The system started it again, so it is probably a service. To see which:", fmt.Sprintf("systemctl status %d", p.pid)}
	case parent.system && runtime.GOOS == "darwin":
		return []string{"The system started it again, so it is probably a service. If you installed", "it with Homebrew, see: brew services list"}
	case parent.system:
		return []string{"The system started it again, so it is probably a service. Stop it in the", "Services app of Windows."}
	}
	return []string{
		fmt.Sprintf("It was started by %s (process %d). Stop that one instead, often by", parent.title(), parent.pid),
		"pressing Ctrl+C in the terminal it runs in.",
	}
}

func isNew(u use, before []use) bool {
	for _, one := range before {
		if one.same(u.process) {
			return false
		}
	}
	return u.pid != 0
}

// waitClosed waits until the program doesn't have the port any more.
func waitClosed(u use, patience time.Duration) bool {
	for end := time.Now().Add(patience); ; time.Sleep(100 * time.Millisecond) {
		found, err := listeners()
		if err != nil {
			return false
		}
		still := false
		for _, one := range found {
			still = still || one.port == u.port && one.pid == u.pid
		}
		if !still {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}

// handsOff gives a reason not to stop a program, and what to do instead. The
// service is the name of the one that the program is, if it is one.
func handsOff(u use, service string) (string, []string) {
	name := strings.ToLower(u.name)
	switch {
	case strings.Contains(name, "docker") || name == "vpnkit" || u.pid == 0:
		if container := containerOn(u.port); container != "" {
			return "It is the Docker container " + container + ".", []string{"To stop it: docker stop " + container}
		}
		if u.pid != 0 {
			return "It belongs to Docker. Stopping it would stop all your containers.",
				[]string{"See which container uses the port with: docker ps"}
		}
		return "It belongs to another user or to the system.",
			[]string{fmt.Sprintf("To see more: sudo hogport %d", u.port)}
	case name == "wslrelay" || name == "wslhost":
		return "The program runs inside WSL, the Linux system in Windows.",
			[]string{fmt.Sprintf("Look for it there, with: wsl ss -ltnp \"sport = :%d\"", u.port)}
	case runtime.GOOS == "darwin" && name == "controlcenter" && (u.port == 5000 || u.port == 7000):
		return "This is AirPlay Receiver, a part of macOS.",
			[]string{"Turn it off in System Settings > General > AirDrop & Handoff, or use another", "port."}
	case runtime.GOOS == "windows" && u.pid == 4 && u.port != 139 && u.port != 445:
		return "Windows itself has the port open for another program, often IIS.",
			[]string{"To see which: netsh http show servicestate"}
	case service != "" && runtime.GOOS == "windows":
		return "It is the Windows service " + service + ".",
			[]string{"To stop it: net stop \"" + service + "\"", "Do that in a terminal that you opened with \"Run as administrator\"."}
	case service != "":
		return "It is the service " + service + ", which the system may start again.",
			[]string{"To stop it: sudo systemctl stop " + service}
	case u.system && runtime.GOOS == "linux":
		return "It is a part of the system, so hogport won't stop it.",
			[]string{"If it is a service that you installed, use: sudo systemctl stop <name>"}
	case u.system:
		return "It is a part of the system, so hogport won't stop it.", []string{"Use another port."}
	}
	return "", nil
}
