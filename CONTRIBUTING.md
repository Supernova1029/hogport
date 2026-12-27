# Contributing

Thanks for helping out.

**Found a bug or have an idea?** [Open an issue](https://github.com/Supernova1029/hogport/issues/new/choose). For anything big, please open one before writing the code.

## Changing the code

You need [Go](https://go.dev) 1.22 or newer.

```
git clone https://github.com/Supernova1029/hogport
cd hogport
go build
go test ./...
```

| File | What is in it |
|---|---|
| `main.go` | The command line |
| `ports.go` | Who uses which port, and for which project |
| `stop.go` | Stopping a program, and when not to |
| `system_*.go` | Reads ports and programs on each system |
| `parse.go` | Reads the text that the systems report |
| `screen.go` | Prints it |

The tests start small servers of their own, and find and stop those. They leave your other programs alone.

Before opening a pull request:

- Run `gofmt -w .`, `go vet ./...` and `go test ./...`.
- Add a test if you fix a bug or add a feature.
- Use only the standard library. Having no dependencies is a goal of this project.
