# hogport

[![CI](https://github.com/Supernova1029/hogport/actions/workflows/ci.yml/badge.svg)](https://github.com/Supernova1029/hogport/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/Supernova1029/hogport)](https://github.com/Supernova1029/hogport/releases/latest)
[![MIT license](https://img.shields.io/github/license/Supernova1029/hogport)](LICENSE)

"Port 3000 is already in use." By what? Hogport shows which program and project is hogging a port, and stops it if you say so.

```
$ hogport 3000

  Port 3000 is used by node (vite)
  Project   C:\Users\ada\projects\my-shop
  Command   "node" "C:\Users\ada\projects\my-shop\node_modules\vite\bin\vite.js"
  Running   for 9 days
  Open to   this computer only
  Process   28304

  Stop it? (y/n) y
  Stopped. Port 3000 is free.
```

Without a port, it lists them all. It's a good way to find servers you forgot about:

```
$ hogport

  Your projects
   3000   node (vite)           C:\Users\ada\projects\my-shop
   5000   python (app.py)       C:\Users\ada\projects\api
   8000*  python (http.server)  C:\Users\ada\projects\notes

  Other programs
   6463   Discord
  27036*  steam

  11 ports of the system or other users left out. See them with -all
  * open to your whole network, unless a firewall blocks it
```

## Install

Download the file for your system from the [latest release](https://github.com/Supernova1029/hogport/releases/latest). It is one program with nothing to install. Rename it to `hogport` (`hogport.exe` on Windows) and put it in a folder on your PATH. On macOS and Linux, run `chmod +x hogport` first.

Or, if you have [Go](https://go.dev) 1.22 or newer:

```
go install github.com/Supernova1029/hogport@latest
```

## Use it

| Command | What it does |
|---|---|
| `hogport` | Lists the ports in use |
| `hogport -all` | Lists them all, with those of the system |
| `hogport 3000` | Shows who uses the port, and offers to stop it |
| `hogport -stop 3000` | Stops it without asking, for scripts |
| `hogport 3000 5173` | Does the same for more than one port |

You can also paste an address, like `hogport http://localhost:3000/`.

For ports, the exit code is 0 if all are free at the end, 1 if one is still in use, and 2 if something went wrong. So `hogport -stop 3000 && npm start` only starts when the port is free.

## When stopping a program isn't the answer

Hogport tells you what to do instead:

- **Docker:** it names the container and the command to stop it, because stopping Docker's own program would stop all your containers.
- **Services:** databases and web servers often run as a service of Windows or Linux, which starts them again. It names the service and the command to stop it.
- **Reserved by Windows:** sometimes no program uses a port, but you still get "access denied". Windows reserves ports for Hyper-V, WSL and Docker without telling you.
- **It comes back:** tools like nodemon start a server again when it stops. Hogport notices, and shows which program does it.
- **AirPlay on a Mac:** it uses port 5000 and 7000. You can turn it off in the settings.
- **WSL:** the program runs inside Linux, so it has to be stopped there.
- **The system:** hogport won't stop parts of Windows, macOS or Linux.

## Is it safe?

It stops nothing without a yes, unless you use `-stop`. Right before stopping a program, it checks that it is still the same one.

On macOS and Linux, a program is first asked to stop, so that it can save its work. It is only forced if you agree, or with `-stop` if it doesn't react within 5 seconds. Windows can't ask programs like servers, so there they are stopped at once. **Work that isn't saved is lost.**

Hogport doesn't use the internet.

## Limits

- It shows TCP ports that wait for connections, which is what servers use. It doesn't show UDP.
- Programs of other users, or that run as administrator, show less. Use `sudo`, or a terminal opened as administrator.

## Contributing

Bug reports and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
