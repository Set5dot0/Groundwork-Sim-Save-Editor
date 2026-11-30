# Groundwork Save Editor source

This folder contains the Go source for the [v0.1.0 Windows release](https://github.com/Set5dot0/Groundwork-Sim-Save-Editor/releases/tag/v0.1.0).

## Build on Windows

Install Go 1.22 or later. The release was built with Go 1.25.10. From the repository root, run these commands in PowerShell.

```powershell
Set-Location source
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go build -buildvcs=false -trimpath -ldflags '-H windowsgui -s -w' -o Groundwork_Save_Editor.exe .
```

## Run the tests

From the `source` folder, run `go test ./...`. Codec and balance tests use generated data. Save-file integration tests run when `GROUNDWORK_EDITOR_FIXTURES` points to a directory containing compatible saves named `slot-01.groundwork-simulator`, `slot-02.groundwork-simulator`, `slot-03.groundwork-simulator`, and `legacy-fixture.groundwork-simulator`. The numbered slots use format 2 and the legacy fixture uses format 1.

## Source files

| Files | Purpose |
| --- | --- |
| `editor_windows.go` | Native Windows window, file picker, drag and drop, and field controls |
| `editor.go` | Field parsing, balance calculation, validation, and export |
| `container.go`, `container_v2.go` | Game save formats 1 and 2, checksums, and compression |
| `msgpack.go` | MessagePack parsing and field editing |
| `publish_windows.go`, `publish_other.go` | Writing new save copies without replacing existing files |

Third-party notices and format reference attribution are in [licenses/](licenses/).
