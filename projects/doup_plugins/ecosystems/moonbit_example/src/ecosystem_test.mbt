///|
fn dependency(name : String, version : String) -> @plugin.Dependency {
  { name, registry: None, occurrences: [], current_version: version, }
}

///|
test "discover_deps returns the mocked dependencies, sorted by name" {
  let deps = @src.Ecosystem::new().discover_deps()
  assert_eq(deps.map(dep => dep.name), ["is-even", "left-pad"])
  assert_eq(deps[0].current_version, "0.1.0")
  assert_eq(deps[0].occurrences, [
    {
      manifest_path: "package.json",
      lock_path: None,
      current_version: "^0.1.0",
      locked_version: None,
    },
  ])
}

///|
test "discover_deps returns the configured dependencies" {
  let ecosystem = @src.Ecosystem::new()
  ecosystem.configure(
    "{\"moonbit_example_mock_deps\": {\"zz\": \"1.0.0\", \"a-longer-name\": \"2.0.0\", \"b\": \"3.0.0\"}}",
  )
  // By name, not by length.
  assert_eq(ecosystem.discover_deps().map(dep => dep.name), [
    "a-longer-name", "b", "zz",
  ])
}

///|
test "a rejected config keeps the previous one" {
  let ecosystem = @src.Ecosystem::new()
  ecosystem.configure("{\"moonbit_example_mock_deps\": {\"b\": \"1.0.0\"}}")
  let _ = raised(() => ecosystem.configure("[]"))
  assert_eq(ecosystem.discover_deps().map(dep => dep.name), ["b"])
}

///|
test "the mocked mirrors each know part of the registry" {
  let mirrors = @src.Ecosystem::new().mirrors
  assert_eq(mirrors.map(mirror => mirror.lookup("left-pad")), [
    Some({ next: "1.3.0", latest: None, }),
    None,
  ])
  assert_eq(mirrors.map(mirror => mirror.lookup("is-even")), [
    None,
    Some({ next: "0.1.2", latest: Some("1.0.0"), }),
  ])
}

///|
test "pick_versions returns the first answer" {
  let first : @plugin.Versions = { next: "1.1.0", latest: None, }
  let second : @plugin.Versions = { next: "1.2.0", latest: None, }
  assert_eq(
    @src.pick_versions(dependency("dep", "1.0.0"), [
      None,
      Some(first),
      Some(second),
    ]),
    Some(first),
  )
}

///|
test "pick_versions returns none when up to date" {
  assert_eq(@src.pick_versions(dependency("dep", "1.0.0"), [None, None]), None)
  assert_eq(@src.pick_versions(dependency("dep", "1.0.0"), []), None)
  assert_eq(
    @src.pick_versions(dependency("dep", "1.1.0"), [
      Some({ next: "1.1.0", latest: None, }),
    ]),
    None,
  )
}

///|
test "fetch_release_notes & apply_updates are unsupported" {
  let ecosystem = @src.Ecosystem::new()
  let dep = dependency("dep", "1.0.0")
  let notes = raised(() => ignore(ecosystem.fetch_release_notes(dep, "1.1.0")))
  assert_eq(@src.to_guest_error(notes).kind, UNSUPPORTED)
  let updates = raised(() => ecosystem.apply_updates(dep, "1.1.0"))
  assert_eq(@src.to_guest_error(updates).kind, UNSUPPORTED)
}
