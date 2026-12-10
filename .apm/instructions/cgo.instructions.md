---
description: Keep every Go module buildable with CGO disabled.
applyTo: "projects/**,go.work,go.mod,go.sum"
---

### Builds Must Work With CGO Disabled

doup is cross-compiled for many platforms, so everything that ships must build with `CGO_ENABLED=0`.

- Never add a dependency that needs cgo (eg: `mattn/go-sqlite3`; prefer a pure Go alternative such as
  `modernc.org/sqlite`).
- Avoid stdlib packages that switch to cgo by default, eg: `os/user` and `net` (when using the system resolver). Use
  `//go:build` constraints, pure Go build tags (`osusergo`, `netgo`) or alternatives (eg: `$HOME`, `os.UserHomeDir`).
- Do not add `import "C"` anywhere in shipped code.
- Tests may use cgo (eg: `go test -race`), but the non-test build must not depend on it.
- Verify with `CGO_ENABLED=0 go build ./...` (prefixed with `pixi run --`) in each module you touch.
