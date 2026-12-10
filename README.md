# doup (built with Go)

This repo is an attempt to port [doup](https://github.com/brad-jones/doup) from Rust to Go.

**Why?** Money & time. doup's Rust CI builds are slow, & slow builds on GitHub Actions cost real money in runner
minutes. Go compiles fast, cross-compiles to every target from any host out of the box, & lets face it is a garbage
collected language without the borrow checker pain.

## Prior Art

- [doup-zig](https://github.com/brad-jones/doup-zig): Ultimately failed because [zwasm](https://github.com/zwasm/zwasm)
  does not support all the WASI P3 features we need. _More details at
  [`README.md`](https://github.com/brad-jones/doup-zig/blob/master/README.md)._

- [doup-bun](https://github.com/brad-jones/doup-bun): A completely different architecture based on JSON-RPC over STDIO
  and sand-boxed by docker. I wouldn't go so far as to say it failed, I actually think the docker based plugin
  architecture might have legs. It's built on mature & ubiquitous technology thats simple and easy to reason about.
  _More details on the unique plugin plumbing can be found at
  [`doup-core/README.md`](https://github.com/brad-jones/doup-bun/blob/master/projects/doup-core/README.md)._

### [Wazy](https://github.com/samyfodil/wazy)

_A port / fork of [wazero](https://github.com/wazero/wazero)._

But with support for WASI P3 out of the box, at least thats the theory. This port of doup to Go will prove that.
