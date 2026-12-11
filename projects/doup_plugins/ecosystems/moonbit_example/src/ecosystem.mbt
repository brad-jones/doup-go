///|
/// What discover-deps finds when the config doesn't say otherwise, name to version.
fn mock_deps() -> Map[String, String] {
  { "left-pad": "1.0.0", "is-even": "0.1.0" }
}

///|
/// One mirror of the registry, mocked.
///
/// A real plugin would make each lookup an HTTP request (an `async fn` calling `wasi:http@0.3`), & as lookup-versions
/// asks every mirror in a task of its own, those requests would be in flight at once: under WASI 0.3 a task blocked on
/// an async import lets the others run.
pub struct Mirror {
  priv registry : Map[String, @plugin.Versions]
}

///|
/// A mirror of the mocked registry, name to versions.
pub fn Mirror::new(registry : Map[String, @plugin.Versions]) -> Mirror {
  { registry, }
}

///|
/// The versions of the dependency called `name`, or `None` when the mirror doesn't know it.
pub fn Mirror::lookup(self : Mirror, name : String) -> @plugin.Versions? {
  self.registry.get(name)
}

///|
/// The mirrors lookup-versions asks, each knowing part of the mocked registry. A dependency none of them know is up
/// to date.
fn mock_mirrors() -> Array[Mirror] {
  [
    Mirror::new({ "left-pad": { next: "1.3.0", latest: None, } }),
    Mirror::new({ "is-even": { next: "0.1.2", latest: Some("1.0.0"), } }),
  ]
}

///|
/// The plugin's state, kept by an instance between its exports. It mocks an ecosystem rather than reading the
/// workspace or a registry.
pub struct Ecosystem {
  priv mut config : Config
  /// The mirrors lookup-versions asks, see `Mirror`.
  mirrors : Array[Mirror]
}

///|
/// An Ecosystem of the mocked registry's mirrors.
pub fn Ecosystem::new(mirrors~ : Array[Mirror] = mock_mirrors()) -> Ecosystem {
  { config: { mock_deps: None, }, mirrors, }
}

///|
/// Keeps the plugin's config, see `Config::parse`.
pub fn Ecosystem::configure(
  self : Ecosystem,
  raw : String,
) -> Unit raise PluginError {
  self.config = Config::parse(raw)
}

///|
/// The mocked dependencies, sorted by name, each declared once in package.json.
pub fn Ecosystem::discover_deps(self : Ecosystem) -> Array[@plugin.Dependency] {
  let deps = self.config.mock_deps.unwrap_or_else(mock_deps)
  let names = deps.keys().collect()
  // By code unit, as String's own `compare` orders shorter strings first.
  names.sort_by(String::lexical_compare)
  names.map(name => {
    let version = deps[name]
    {
      name,
      registry: None,
      occurrences: [
        {
          manifest_path: "package.json",
          lock_path: None,
          current_version: "^\{version}",
          locked_version: None,
        },
      ],
      current_version: version,
    }
  })
}

///|
/// The versions lookup-versions returns, given every mirror's answer (in the order they were asked): the first that
/// knows `dependency`, or `None` when it's up to date (no mirror knows it, or it's already at the next version).
pub fn pick_versions(
  dependency : @plugin.Dependency,
  answers : Array[@plugin.Versions?],
) -> @plugin.Versions? {
  for answer in answers {
    if answer is Some(versions) {
      return if versions.next == dependency.current_version {
        None
      } else {
        Some(versions)
      }
    }
  }
  None
}

///|
/// Optional & not implemented.
pub fn Ecosystem::fetch_release_notes(
  _self : Ecosystem,
  _dependency : @plugin.Dependency,
  _to : String,
) -> Array[@plugin.ReleaseNote] raise PluginError {
  raise unsupported("fetch-release-notes")
}

///|
/// Not implemented.
pub fn Ecosystem::apply_updates(
  _self : Ecosystem,
  _dependency : @plugin.Dependency,
  _to : String,
) -> Unit raise PluginError {
  raise unsupported("apply-updates")
}
