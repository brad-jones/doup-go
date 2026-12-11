///|
/// The config key of the mocked dependencies.
const MOCK_DEPS_KEY : String = "moonbit_example_mock_deps"

///|
/// The plugin's config: the repo config's `with`, a JSON object shared by every plugin, so keys the plugin doesn't
/// know are ignored rather than rejected.
pub(all) struct Config {
  /// Replaces the dependencies discover-deps returns, name to version.
  mock_deps : Map[String, String]?
}

///|
/// Parses & validates the config configure is called with.
pub fn Config::parse(raw : String) -> Config raise PluginError {
  let json = @json.parse(raw) catch {
    err =>
      raise PluginError(
        kind=INVALID_CONFIG,
        message="the config is not a valid JSON object",
        cause=Some(err),
      )
  }
  guard json is Object(fields) else {
    raise PluginError(
      kind=INVALID_CONFIG,
      message="the config is not a JSON object",
      cause=None,
    )
  }
  let mock_deps = match fields.get(MOCK_DEPS_KEY) {
    None | Some(Null) => None
    Some(Object(deps)) => {
      let parsed : Map[String, String] = Map([])
      for name, version in deps {
        guard name != "" && version is String(version) && version != "" else {
          raise invalid_mock_deps()
        }
        parsed[name] = version
      }
      Some(parsed)
    }
    Some(_) => raise invalid_mock_deps()
  }
  { mock_deps, }
}

///|
fn invalid_mock_deps() -> PluginError {
  PluginError(
    kind=INVALID_CONFIG,
    message="\{MOCK_DEPS_KEY} must map non empty names to non empty versions",
    cause=None,
  )
}
