#!/usr/bin/env bun
import { $ } from "bun";
import { Crust } from "@crustjs/core";
import { help, schema } from "@crustjs/extensions";
import { cp, mkdir, rm } from "node:fs/promises";

const repoRoot = `${import.meta.dir}/../../..`;
const fixtures = `${import.meta.dir}/../tests/fixtures`;
const fixturesInRepo = "projects/doup_host/tests/fixtures";

// Pinned toolchains. wazy-build-tinygo is TinyGo & wit-bindgen-go, already tested against wazy.
export const TINYGO_IMAGE = "ghcr.io/samyfodil/wazy-build-tinygo:0.43.0-go1.26.10";
export const RUST_IMAGE = "docker.io/library/rust:1.100-slim";

// Builds the probe plugins the integration tests run into tests/fixtures/bin, see tests/fixtures/README.md.
export async function buildFixtures(flavours: { p2: boolean; p3: boolean }) {
  const user = `${process.getuid?.() ?? 0}:${process.getgid?.() ?? 0}`;
  await mkdir(`${fixtures}/bin`, { recursive: true });

  if (flavours.p2) {
    // The probes implement the WASI 0.2 twin of the contract, a copy of it is their WIT dependency.
    const dep = `${fixtures}/tinygo/wit/deps/doup-go-plugin-sync`;
    await rm(dep, { recursive: true, force: true });
    await mkdir(dep, { recursive: true });
    await cp(`${repoRoot}/projects/doup_wit/sync/plugin.wit`, `${dep}/plugin.wit`);

    // wit-bindgen-go can't print a package whose worlds include another package's `use`, so the bindings are generated
    // from the contract's own package & a WASI only world, while TinyGo builds against the probe worlds.
    const script = [
      "set -eu",
      "rm -rf gen",
      "ln -sfn ../wit/deps bindgen-wasi/deps",
      "wit-bindgen-go generate -o gen ./bindgen-wasi",
      "for w in ecosystem platform; do wit-bindgen-go generate --world $w -o gen ./wit/deps/doup-go-plugin-sync; done",
      "for w in ecosystem platform; do",
      "  tinygo build -target=wasip2 -no-debug --wit-package ./wit --wit-world doup-fixtures:probes/$w-p2 -o ../bin/$w-p2.wasm ./$w",
      "done",
    ].join("\n");
    await $`docker run --rm -e GOWORK=off -v ${repoRoot}:/src -w /src/${fixturesInRepo}/tinygo --user ${user} ${TINYGO_IMAGE} sh -c ${script}`;
  }

  if (flavours.p3) {
    // rustup can't add a target as anyone but root in this image, so it builds as root, caching the registry & target
    // dir in volumes, then hands what it wrote back to the caller.
    const script = [
      "set -eu",
      "rustup target add wasm32-wasip3",
      "cargo build --locked --release --target wasm32-wasip3",
      "for w in ecosystem platform; do cp /target/wasm32-wasip3/release/${w}_p3.wasm ../bin/$w-p3.wasm; done",
      `chown ${user} ../bin/*-p3.wasm Cargo.lock`,
    ].join("\n");
    await $`docker run --rm -e CARGO_TARGET_DIR=/target -v doup-fixtures-cargo:/usr/local/cargo/registry -v doup-fixtures-target:/target -v ${repoRoot}:/src -w /src/${fixturesInRepo}/rust ${RUST_IMAGE} sh -c ${script}`;
  }
}

if (import.meta.main) {
  await new Crust(import.meta.file, {
    description: "Builds the probe plugins of doup_host's integration tests (TinyGo for p2, Rust for p3) in docker.",
  })
    .extend(help(), schema())
    .flags({
      p2: { type: "boolean", default: true, description: "Build the WASI 0.2 (TinyGo) probes." },
      p3: { type: "boolean", default: true, description: "Build the WASI 0.3 (Rust) probes." },
    })
    .action(async ({ flags }) => {
      await buildFixtures({ p2: flags.p2, p3: flags.p3 });
    })
    .execute();
}
