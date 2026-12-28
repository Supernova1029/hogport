package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests start real programs, find them by their port and stop them. The
// programs are copies of this test, that play the part named in HOGPORT_PART.
func TestMain(m *testing.M) {
	part, port := os.Getenv("HOGPORT_PART"), os.Getenv("HOGPORT_PORT")
	switch part {
	case "":
		os.Exit(m.Run())
	case "restarter":
		restarter(port)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
	}
	if part == "copy" {
		time.Sleep(20 * time.Second) // it doesn't notice that the original stops
		os.Exit(0)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if part == "original" {
		socket, _ := listener.(*net.TCPListener).File()
		for i := 0; i < 2; i++ {
			copied := exec.Command(os.Args[0])
			copied.Env = append(os.Environ(), "HOGPORT_PART=copy")
			copied.ExtraFiles = []*os.File{socket}
			if err := copied.Start(); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
		}
	}
	fmt.Println(listener.Addr().(*net.TCPAddr).Port)
	io.Copy(io.Discard, os.Stdin) // ends together with whoever started it
	os.Exit(0)
}

// restarter starts a server again whenever it stops, like nodemon does.
func restarter(port string) {
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	for {
		server := exec.Command(os.Args[0])
		server.Env = append(os.Environ(), "HOGPORT_PART=server", "HOGPORT_PORT="+port)
		server.StdinPipe()
		server.Stdout = os.Stdout
		server.Run()
	}
}

func start(t *testing.T, part, port, folder string) (int, *exec.Cmd) {
	t.Helper()
	command := exec.Command(os.Args[0])
	command.Dir = folder
	command.Env = append(os.Environ(), "HOGPORT_PART="+part, "HOGPORT_PORT="+port)
	in, _ := command.StdinPipe()
	out, _ := command.StdoutPipe()
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		command.Process.Kill()
		command.Wait()
	})
	line, _ := bufio.NewReader(out).ReadString('\n')
	number, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("the server didn't start: %q", line)
	}
	return number, command
}

func newProject(t *testing.T) string {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(folder, "package.json"), []byte("{}"), 0o644)
	os.Mkdir(filepath.Join(folder, "src"), 0o755)
	return folder
}

func show(port int, stop bool, ask func(string) bool) (int, string) {
	var out strings.Builder
	code := showPort(&screen{out: &out}, port, stop, ask)
	return code, out.String()
}

func sameFolder(a, b string) bool {
	one, err1 := os.Stat(a)
	two, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(one, two)
}

func TestFindAndStop(t *testing.T) {
	project := newProject(t)
	port, command := start(t, "server", "0", filepath.Join(project, "src"))

	uses, err := usersOf(port)
	if err != nil || len(uses) != 1 {
		t.Fatalf("got %+v, %v", uses, err)
	}
	found := uses[0]
	if found.pid != command.Process.Pid || found.parent != os.Getpid() || found.system || found.openToNetwork() {
		t.Errorf("got %+v", found)
	}
	if !sameFolder(found.project(), project) {
		t.Errorf("project: got %q, want %q", found.project(), project)
	}
	if name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); found.name != name || !strings.Contains(found.command, name) {
		t.Errorf("got name %q and command %q, want %q", found.name, found.command, name)
	}
	if age := time.Since(found.started); age < -2*time.Second || age > time.Minute {
		t.Errorf("it seems to have started %v ago", age)
	}

	if code, text := show(port, false, nil); code != 1 || !strings.Contains(text, "To stop it") {
		t.Errorf("without a terminal: %d, %s", code, text)
	}
	if code, _ := show(port, false, func(string) bool { return false }); code != 1 {
		t.Errorf("after a no: %d", code)
	}
	if now, _ := usersOf(port); len(now) != 1 {
		t.Fatal("it was stopped without a yes")
	}
	if code, text := show(port, false, func(string) bool { return true }); code != 0 || !strings.Contains(text, "is free") {
		t.Errorf("after a yes: %d, %s", code, text)
	}
	if code, text := show(port, true, nil); code != 0 || !strings.Contains(text, "is free") {
		t.Errorf("on a free port: %d, %s", code, text)
	}
}

func TestStopsOnlyTheSameProgram(t *testing.T) {
	port, _ := start(t, "server", "0", t.TempDir())
	uses, _ := usersOf(port)
	if len(uses) != 1 {
		t.Fatalf("got %+v", uses)
	}
	old := uses[0].process
	old.started = old.started.Add(-time.Hour) // as if its number was used again
	if err := terminate(old, true); err != errGone {
		t.Errorf("got %v", err)
	}
	if now, _ := usersOf(port); len(now) != 1 {
		t.Error("it stopped another program")
	}
}

func TestNoticesARestart(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	number := strconv.Itoa(free.Addr().(*net.TCPAddr).Port)
	free.Close()
	port, parent := start(t, "restarter", number, t.TempDir())
	code, text := show(port, true, nil)
	if code != 1 || !strings.Contains(text, "right after") || !strings.Contains(text, fmt.Sprintf("(process %d)", parent.Process.Pid)) {
		t.Errorf("got %d, %s", code, text)
	}
}

func TestForcesStubbornPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows always stops programs by force")
	}
	defer func(old time.Duration) { stopWait = old }(stopWait)
	stopWait = 500 * time.Millisecond
	port, _ := start(t, "stubborn", "0", t.TempDir())
	asked := []string{}
	code, text := show(port, false, func(question string) bool {
		asked = append(asked, question)
		return len(asked) == 1 // yes to stopping, no to force
	})
	if code != 1 || len(asked) != 2 {
		t.Errorf("got %d after %q, %s", code, asked, text)
	}
	if code, text := show(port, true, nil); code != 0 {
		t.Errorf("by force: %d, %s", code, text)
	}
}

func TestStopsCopiesToo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("programs on Windows don't share a port like this")
	}
	port, _ := start(t, "original", "0", t.TempDir())
	if uses, _ := usersOf(port); len(uses) != 3 {
		t.Fatalf("got %+v", uses)
	}
	code, text := show(port, false, nil)
	if code != 1 || strings.Count(text, "is used by") != 1 || !strings.Contains(text, "and 2 more") {
		t.Errorf("got %d, %s", code, text)
	}
	asked := 0
	if code, _ := show(port, false, func(string) bool { asked++; return false }); code != 1 || asked != 1 {
		t.Errorf("after a no: %d, asked %d times", code, asked)
	}
	if code, text := show(port, true, nil); code != 0 {
		t.Errorf("got %d, %s", code, text)
	}
	if uses, _ := usersOf(port); len(uses) != 0 {
		t.Errorf("still there: %+v", uses)
	}
}

func TestIsNew(t *testing.T) {
	now := time.Now()
	before := []use{{process: process{pid: 10, started: now}}}
	for _, c := range []struct {
		pid     int
		started time.Time
		want    bool
	}{
		{10, now, false},
		{11, now, true}, // a Mac only gives whole seconds, so the times can be equal
		{10, now.Add(time.Minute), true},
		{0, time.Time{}, false},
	} {
		if got := isNew(use{process: process{pid: c.pid, started: c.started}}, before); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

func TestHandsOff(t *testing.T) {
	system := use{port: 445, process: process{pid: 900, name: "svchost", system: true}}
	wsl := use{port: 3000, process: process{pid: 901, name: "wslrelay"}}
	docker := use{port: 1, process: process{pid: 902, name: "com.docker.backend"}}
	other := use{port: 1}
	for _, one := range []use{system, wsl, docker, other} {
		if reason, advice := handsOff(one, ""); reason == "" || len(advice) == 0 {
			t.Errorf("%+v can be stopped", one)
		}
	}
	if reason, _ := handsOff(use{port: 3000, process: process{pid: 903, name: "node"}}, ""); reason != "" {
		t.Errorf("node can't be stopped: %s", reason)
	}
	reason, advice := handsOff(use{port: 5432, process: process{pid: 904, name: "postgres", system: true}}, "postgresql-17")
	if !strings.Contains(reason, "service postgresql-17") || !strings.Contains(strings.Join(advice, " "), "stop") {
		t.Errorf("a service: %s %s", reason, advice)
	}
}

func TestServersOfATerminalAreNoService(t *testing.T) {
	port, _ := start(t, "server", "0", t.TempDir())
	uses, _ := usersOf(port)
	if len(uses) != 1 {
		t.Fatalf("got %+v", uses)
	}
	if name := serviceOf(uses[0].process); name != "" {
		t.Errorf("got %q", name)
	}
}

func TestStopSeveral(t *testing.T) {
	one, _ := start(t, "server", "0", t.TempDir())
	two, _ := start(t, "server", "0", t.TempDir())
	if code := run([]string{"-stop", strconv.Itoa(one), strconv.Itoa(two)}); code != 0 {
		t.Errorf("got %d", code)
	}
	for _, port := range []int{one, two} {
		if now, _ := usersOf(port); len(now) != 0 {
			t.Errorf("port %d is still in use", port)
		}
	}
}

func TestRestartAdvice(t *testing.T) {
	now := time.Now()
	child := process{pid: 20, name: "node", started: now}
	nodemon := process{pid: 10, name: "nodemon", started: now.Add(-time.Hour)}
	if text := strings.Join(restartAdvice(child, nodemon), " "); !strings.Contains(text, "nodemon (process 10)") {
		t.Errorf("nodemon: %s", text)
	}
	system := process{pid: 1, name: "systemd", system: true, started: now.Add(-time.Hour)}
	if text := strings.Join(restartAdvice(child, system), " "); !strings.Contains(text, "service") || strings.Contains(text, "Stop that one") {
		t.Errorf("the system: %s", text)
	}
	younger := process{pid: 10, name: "chrome", started: now.Add(time.Minute)}
	for _, parent := range []process{younger, {}} {
		if advice := restartAdvice(child, parent); advice != nil {
			t.Errorf("%+v: %s", parent, advice)
		}
	}
}

func TestList(t *testing.T) {
	folder := newProject(t)
	uses := []use{
		{port: 445, process: process{pid: 4, name: "System", system: true}},
		{port: 3000, process: process{pid: 10, name: "node", folder: folder}},
		{port: 6463, process: process{pid: 11, name: "Discord"}},
	}
	var some, all strings.Builder
	(&screen{out: &some}).list(uses, false)
	(&screen{out: &all}).list(uses, true)
	if text := some.String(); strings.Contains(text, "445") || !strings.Contains(text, "1 port of the system") || strings.Index(text, "3000") > strings.Index(text, "6463") {
		t.Error(text)
	}
	if !strings.Contains(all.String(), "445") {
		t.Error(all.String())
	}
}
