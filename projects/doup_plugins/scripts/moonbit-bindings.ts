#!/usr/bin/env bun
import { existsSync } from "node:fs";
import { rm } from "node:fs/promises";
import path from "node:path";
import { $ } from "bun";
import { Crust } from "@crustjs/core";
import { help, schema } from "@crustjs/extensions";

// What's hand-written under gen/: the implementation of a world's exports, which wit-bindgen only declares (`declare
// pub fn ...`) & so must live in the generated package of the world's exports. They're kept across generations.
const handWritten = new Bun.Glob("exports/world/*/exports.mbt");

// The generated packages of the world's exports, the hand-written files of which use the plugin's own `src` package.
const exportPackages = new Bun.Glob("exports/world/*/moon.pkg");

// Sorts the top-level items of a MoonBit source file, each starting at a `///|` line, keeping what's before the first
// (eg: a header comment) first.
export function sortTopLevelItems(source: string): string {
  const [header, ...items] = source.split(/(?:^|\n+)\/\/\/\|\n/);
  items.sort();
  const sorted = items.map((item) => `///|\n${item.trimEnd()}`).join("\n\n");
  return header.trim() === "" ? `${sorted}\n` : `${header.trimEnd()}\n\n${sorted}\n`;
}

// Regenerates the MoonBit bindings of a plugin's world into <pluginDir>/gen, see projects/doup_plugins/README.md.
export async function moonbitBindings(pluginDir: string, world: string) {
  const genDir = path.join(pluginDir, "gen");

  // The bindings are packages of the plugin's own module (moon.mod), under gen/.
  const moonMod = await Bun.file(path.join(pluginDir, "moon.mod")).text();
  const module = moonMod.match(/^name\s*=\s*"([^"]+)"/m)?.[1];
  if (!module) {
    throw new Error(`${pluginDir}/moon.mod has no name`);
  }

  // gen/ is regenerated from scratch, so nothing stale survives a change to the WIT, except the hand-written files.
  const kept = new Map<string, string>();
  if (existsSync(genDir)) {
    for await (const file of handWritten.scan({ cwd: genDir })) {
      kept.set(file, await Bun.file(path.join(genDir, file)).text());
    }
  }
  await rm(genDir, { recursive: true, force: true });

  const bindgenArgs = [
    ...["moonbit", path.join(pluginDir, "wit"), "--world", world, "--out-dir", genDir],
    // moon.mod is the plugin's own, & the exports' packages go in gen/exports (rather than gen/gen).
    ...["--ignore-module-file", "--gen-dir", "exports", "--project-name", `${module}/gen`],
    ...["--derive-eq", "--derive-debug"],
  ];
  await $`wit-bindgen ${bindgenArgs}`.quiet();

  for (const [file, text] of kept) {
    await Bun.write(path.join(genDir, file), text);
  }

  // The generated moon.pkg of the exports' package only imports other generated packages.
  for await (const file of exportPackages.scan({ cwd: genDir })) {
    const pkg = Bun.file(path.join(genDir, file));
    const text = await pkg.text();
    const patched = text.replace(/^import \{\n/m, `import {\n  "${module}/src" @src,\n`);
    if (patched === text) {
      throw new Error(`gen/${file} has no import block to add the plugin's src package to`);
    }
    await Bun.write(pkg, patched);
  }

  // wit-bindgen writes the top-level items of its ffi.mbt files in a different order every time (they come from hash
  // maps), so they're sorted, lest every generation change them. Their order means nothing to MoonBit.
  for await (const file of new Bun.Glob("**/ffi.mbt").scan({ cwd: genDir })) {
    const ffi = Bun.file(path.join(genDir, file));
    await Bun.write(ffi, sortTopLevelItems(await ffi.text()));
  }

  // So `moon fmt --check` (task lint) passes over the whole module, the generated code included.
  await $`moon fmt`.cwd(pluginDir).quiet();
}

if (import.meta.main) {
  await new Crust(import.meta.file, {
    description: "Regenerates a MoonBit plugin's bindings (gen/) with wit-bindgen, keeping its hand-written exports.",
  })
    .extend(help(), schema())
    .flags({
      dir: { type: "string", default: ".", description: "The plugin's directory, holding its moon.mod & wit/." },
      world: { type: "string", default: "plugin", description: "The world of the plugin's WIT package to bind." },
    })
    .action(async ({ flags }) => {
      await moonbitBindings(path.resolve(flags.dir), flags.world);
    })
    .execute();
}
