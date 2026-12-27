// Hogport shows which program and project is using a port, and stops it if
// you say so.
package main

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// version is set when a release is built.
var version = "dev"

const usage = `Hogport shows which program is using a port.

  hogport              lists the ports in use
  hogport -all         lists them all, with those of the system
  hogport 3000         shows who uses port 3000, and offers to stop it
  hogport -stop 3000   stops it without asking

  -version             shows the version

For a port, it exits with 0 if the port is free at the end, 1 if it is still
in use, and 2 if something went wrong.
`

type options struct {
	all, stop, version, help bool
	port                     int // 0 if none was given
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	screen := newScreen(os.Stdout)
	switch {
	case opts.help:
		fmt.Print(usage)
		return 0
	case opts.version:
		fmt.Println("hogport", version)
		return 0
	case opts.port == 0:
		uses, err := portsInUse()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Couldn't read the ports in use:", err)
			return 2
		}
		screen.list(uses, opts.all)
		return 0
	}
	var ask func(string) bool
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 && screen.terminal {
		ask = askOn(os.Stdin, os.Stdout)
	}
	return showPort(screen, opts.port, opts.stop, ask)
}

func parseArgs(args []string) (options, error) {
	var opts options
	for _, arg := range args {
		switch strings.Replace(arg, "--", "-", 1) { // both ways are common
		case "-all", "-a":
			opts.all = true
		case "-stop", "-s":
			opts.stop = true
		case "-version", "-v":
			opts.version = true
		case "-help", "-h":
			opts.help = true
		default:
			if strings.HasPrefix(arg, "-") {
				return opts, fmt.Errorf("there is no option %s. See hogport -help", arg)
			}
			if opts.port != 0 {
				return opts, fmt.Errorf("give one port at a time, like this: hogport 3000")
			}
			port, err := parsePort(arg)
			if err != nil {
				return opts, err
			}
			opts.port = port
		}
	}
	if opts.stop && opts.port == 0 {
		return opts, fmt.Errorf("say which port to stop, like this: hogport -stop 3000")
	}
	return opts, nil
}

// parsePort accepts 3000, :3000, localhost:3000 and http://localhost:3000/x.
func parsePort(text string) (int, error) {
	digits := text
	if parsed, err := url.Parse(text); err == nil && parsed.Port() != "" {
		digits = parsed.Port()
	} else if i := strings.LastIndex(text, ":"); i >= 0 {
		digits = strings.TrimSuffix(text[i+1:], "/")
	}
	port, err := strconv.ParseUint(digits, 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("%q isn't a port. Ports are numbers from 1 to 65535", text)
	}
	return int(port), nil
}

// askOn returns a function that asks a question. Only a clear yes counts.
func askOn(in io.Reader, out io.Writer) func(string) bool {
	reader := bufio.NewReader(in)
	return func(question string) bool {
		fmt.Fprintf(out, "  %s (y/n) ", question)
		answer, _ := reader.ReadString('\n')
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes"
	}
}
