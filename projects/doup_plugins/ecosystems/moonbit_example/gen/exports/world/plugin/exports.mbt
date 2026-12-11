// Hand-written, never generated: the bindings task keeps this file & adds `src` to this package's imports. It
// implements the exports the generated top.mbt declares, wiring each to src (where everything else lives), see
// ../../../../README.md.

///|
/// The instance's state, an instance only ever runs one export at a time.
let ecosystem : @src.Ecosystem = @src.Ecosystem::new()

///|
pub fn configure(config : String) -> Result[Unit, @types.GuestError] {
  ecosystem.configure(config) catch {
    err => return Err(@src.to_guest_error(err))
  }
  Ok(())
}

///|
#warnings("-unused_async")
pub async fn discover_deps(
  _background_group : @async-core.TaskGroup[Unit],
) -> Result[Array[@plugin.Dependency], @types.GuestError] {
  Ok(ecosystem.discover_deps())
}

///|
/// Asks every mirror at once, each in a task of its own, then picks the first answer, see `@src.pick_versions`.
pub async fn lookup_versions(
  dependency : @plugin.Dependency,
  _background_group : @async-core.TaskGroup[Unit],
) -> Result[@plugin.Versions?, @types.GuestError] {
  let answers = @async-core.with_task_group(group => {
    let lookups = ecosystem.mirrors.map(mirror => {
      group.spawn(() => mirror.lookup(dependency.name))
    })
    let answers = []
    for lookup in lookups {
      answers.push(lookup.wait())
    }
    answers
  }) catch {
    err => return Err(@src.to_guest_error(err))
  }
  Ok(@src.pick_versions(dependency, answers))
}

///|
#warnings("-unused_async")
pub async fn fetch_release_notes(
  dependency : @plugin.Dependency,
  to : String,
  _background_group : @async-core.TaskGroup[Unit],
) -> Result[Array[@plugin.ReleaseNote], @types.GuestError] {
  Ok(ecosystem.fetch_release_notes(dependency, to)) catch {
    err => Err(@src.to_guest_error(err))
  }
}

///|
#warnings("-unused_async")
pub async fn apply_updates(
  dependency : @plugin.Dependency,
  to : String,
  _background_group : @async-core.TaskGroup[Unit],
) -> Result[Unit, @types.GuestError] {
  Ok(ecosystem.apply_updates(dependency, to)) catch {
    err => Err(@src.to_guest_error(err))
  }
}
