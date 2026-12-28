package main

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseArgs(t *testing.T) {
	for text, want := range map[string]options{
		"":                          {},
		"-all":                      {all: true},
		"--all":                     {all: true},
		"3000":                      {ports: []int{3000}},
		":3000":                     {ports: []int{3000}},
		"localhost:3000":            {ports: []int{3000}},
		"[::1]:3000":                {ports: []int{3000}},
		"http://localhost:3000/a?b": {ports: []int{3000}},
		"-stop 3000":                {ports: []int{3000}, stop: true},
		"3000 --stop":               {ports: []int{3000}, stop: true},
		"3000 :5173 -stop 3000":     {ports: []int{3000, 5173}, stop: true},
	} {
		if got, err := parseArgs(strings.Fields(text)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v, %v", text, got, err)
		}
	}
	for _, text := range []string{"0", "65536", "-1", "node", "3000 node", "-stop", "-kill 3000", "30 00", "http://localhost"} {
		if got, err := parseArgs(strings.Fields(text)); err == nil {
			t.Errorf("%q was accepted as %+v", text, got)
		}
	}
}

func TestAskOn(t *testing.T) {
	for answer, want := range map[string]bool{"y\n": true, "YES\r\n": true, "n\n": false, "\n": false, "": false, "yo\n": false} {
		var out strings.Builder
		if got := askOn(strings.NewReader(answer), &out)("Stop it?"); got != want {
			t.Errorf("%q: got %v", answer, got)
		}
	}
}

func TestParseProcNet(t *testing.T) {
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	four := parseProcNet(head +
		"   0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 4242 1 0 100 0 0 10 0\n" +
		"   1: 0100007F:0BB8 0100007F:9999 01 00000000:00000000 00:00000000 00000000  1000        0 4243 1 0 100 0 0 10 0\n")
	if want := map[string]listener{"4242": {port: 3000, address: netip.MustParseAddr("127.0.0.1")}}; !reflect.DeepEqual(four, want) {
		t.Errorf("IPv4: %v", four)
	}
	six := parseProcNet(head +
		"   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 77 1 0\n")
	if want := map[string]listener{"77": {port: 8080, address: netip.IPv6Loopback()}}; !reflect.DeepEqual(six, want) {
		t.Errorf("IPv6: %v", six)
	}
}

func TestParseStat(t *testing.T) {
	parent, ticks := parseStat("1234 (a) b (c) S 77 1234 1234 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 11 0 98765 1000 200")
	if parent != 77 || ticks != 98765 {
		t.Errorf("got %d, %d", parent, ticks)
	}
	if parent, ticks := parseStat("nonsense"); parent != 0 || ticks != 0 {
		t.Errorf("nonsense: got %d, %d", parent, ticks)
	}
}

func TestParseLsof(t *testing.T) {
	got := parseLsof("p501\nf22\nn*:3000\nf23\nn[::1]:5173\np777\nf4\nn127.0.0.1:8080\n")
	want := []listener{
		{3000, netip.IPv4Unspecified(), 501},
		{5173, netip.IPv6Loopback(), 501},
		{8080, netip.MustParseAddr("127.0.0.1"), 777},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestParsePs(t *testing.T) {
	parent, started, path := parsePs("  501 Mon Dec  7 09:05:01 2026 /Applications/My App.app/Contents/MacOS/My App\n")
	if parent != 501 || path != "/Applications/My App.app/Contents/MacOS/My App" || !started.Equal(time.Date(2026, 12, 7, 9, 5, 1, 0, time.Local)) {
		t.Errorf("got %d, %v, %q", parent, started, path)
	}
}

func TestParseReserved(t *testing.T) {
	text := "\r\nProtokoll tcp Portausschlussbereiche\r\n\r\nStartport    Endport\r\n----------    --------\r\n      2969        3068\r\n     50000       50059     *\r\n"
	if from, to, found := parseReserved(text, 3000); !found || from != 2969 || to != 3068 {
		t.Errorf("3000: %d, %d, %v", from, to, found)
	}
	if _, _, found := parseReserved(text, 50059); !found {
		t.Error("50059 is reserved")
	}
	if _, _, found := parseReserved(text, 3069); found {
		t.Error("3069 isn't reserved")
	}
}

func TestTitle(t *testing.T) {
	for _, c := range []struct{ name, command, want string }{
		{"node", `"node" "C:\sonar\node_modules\.bin\\..\vite\bin\vite.js" --port 5173`, "node (vite)"},
		{"node", "node /home/me/app/node_modules/.bin/next dev", "node (next)"},
		{"node", "node /app/node_modules/@angular/cli/bin/ng.js serve", "node (@angular/cli)"},
		{"node", "node /app/node_modules/.pnpm/vite@5.4.0/node_modules/vite/bin/vite.js", "node (vite)"},
		{"node", "node /app/node_modules/.pnpm/@angular+cli@18.0.0/node_modules/@angular/cli/bin/ng.js serve", "node (@angular/cli)"},
		{"node", "node /Users/me/my shop/node_modules/vite/bin/vite.js", "node (vite)"}, // on a Mac
		{"node", "node server.js", "node (server.js)"},
		{"node", `"C:\Program Files\nodejs\node.exe" --watch "C:\my shop\src\Server.TS" 3000`, "node (Server.TS)"},
		{"node", "node --require /app/node_modules/tsx/dist/preflight.cjs --import file:///app/node_modules/tsx/dist/loader.mjs api.ts", "node (api.ts)"},
		{"node", "next-server (v15.1.0)", "node (next-server)"},
		{"node", `node -e "require('/app/node_modules/vite')"`, "node"},
		{"node", "node", "node"},
		{"node", "", "node"},
		{"python", "python manage.py runserver -m x", "python (manage.py)"},
		{"python", `python -X dev "C:\my api\app.py"`, "python (app.py)"},
		{"python3.12", "/srv/venv/bin/python /srv/venv/bin/uvicorn main:app", "python3.12 (uvicorn)"},
		{"python", `C:\venv\Scripts\python.exe "C:\venv\Scripts\flask.exe" run`, "python (flask)"},
		{"python", `python -c "import a.py" -m x`, "python"},
		{"python3.12", "python3 -m http.server 8000", "python3.12 (http.server)"},
		{"java", `java -Xmx1g -jar C:\tools\server.jar`, "java (server.jar)"},
		{"steam", "steam -m x", "steam"},
		{"", "", "unknown"},
	} {
		if got := (process{name: c.name, command: c.command}).title(); got != c.want {
			t.Errorf("%q: got %q, want %q", c.command, got, c.want)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	args := []string{"node", "/home/me/my shop/server.js", "", "--port=1"}
	command := joinCommand(args)
	if want := `node "/home/me/my shop/server.js" "" --port=1`; command != want {
		t.Errorf("joined: %s", command)
	}
	if got := splitCommand("  " + command + " "); !reflect.DeepEqual(got, args) {
		t.Errorf("split: %q", got)
	}
	if got := splitCommand(""); len(got) != 0 {
		t.Errorf("nothing: %q", got)
	}
}

func TestParseCgroup(t *testing.T) {
	for text, want := range map[string]string{
		"0::/system.slice/nginx.service\n":                                                "nginx",
		"0::/system.slice/system-postgresql.slice/postgresql@16-main.service\n":           "postgresql@16-main",
		"12:pids:/system.slice/a.service\n1:name=systemd:/system.slice/a.service\n0::/\n": "a",
		"0::/system.slice/docker-0123.scope\n":                                            "",
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/konsole.service\n":    "",
		"0::/\n": "",
		"":       "",
	} {
		if got := parseCgroup(text); got != want {
			t.Errorf("%q: got %q", text, got)
		}
	}
}

func TestProgramIn(t *testing.T) {
	for command, want := range map[string]string{
		`"C:\Program Files\PostgreSQL\17\bin\pg_ctl.exe" runservice -N "postgresql"`: `C:\Program Files\PostgreSQL\17\bin\pg_ctl.exe`,
		`C:\Program Files\My App\app.EXE -x`:                                         `C:\Program Files\My App\app.EXE`,
		`C:\tools\server run`:                                                        `C:\tools\server`,
		"":                                                                           "",
	} {
		if got := programIn(command); got != want {
			t.Errorf("%q: got %q", command, got)
		}
	}
}

func TestClean(t *testing.T) {
	got := clean(process{name: "no\x1b[31mde\u202e", command: "a\n  b\tc"})
	if got.name != "no[31mde" || got.command != "a b c" {
		t.Errorf("got %q, %q", got.name, got.command)
	}
}

func TestSplitCopies(t *testing.T) {
	originals, copies := splitCopies([]use{
		{port: 80, process: process{pid: 12, parent: 11, name: "nginx"}}, // numbers can start again, so a copy can come first
		{port: 80, process: process{pid: 30, parent: 1, name: "nginx"}},
		{port: 80, process: process{pid: 11, parent: 30, name: "nginx"}},
		{port: 81, process: process{pid: 13, parent: 30, name: "nginx"}}, // another port
		{port: 80, process: process{pid: 14, parent: 30, name: "node"}},  // another program
		{port: 80},
		{port: 80},
	})
	if len(originals) != 5 || len(copies) != 2 || copies[0].pid != 12 || copies[1].pid != 11 {
		t.Errorf("got %+v and %+v", originals, copies)
	}
	if got := copies[0].original(append(originals, copies...)); got != 30 {
		t.Errorf("the original is %d", got)
	}
}

func TestGroup(t *testing.T) {
	uses := group([]listener{
		{8080, netip.IPv4Unspecified(), 5},
		{3000, netip.MustParseAddr("127.0.0.1"), 9},
		{3000, netip.IPv6Loopback(), 9},
		{3000, netip.IPv6Loopback(), 4},
	})
	if len(uses) != 3 || uses[0].pid != 4 || uses[1].pid != 9 || len(uses[1].addresses) != 2 || uses[2].port != 8080 {
		t.Fatalf("got %+v", uses)
	}
	if uses[1].openToNetwork() || !uses[2].openToNetwork() {
		t.Error("only port 8080 is open to the network")
	}
}
