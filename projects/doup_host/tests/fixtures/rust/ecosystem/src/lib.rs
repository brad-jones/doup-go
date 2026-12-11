//! A WASI 0.3 (async) ecosystem plugin that probes what the host grants it, see ../../README.md.

#[allow(clippy::too_many_arguments)]
mod bindings {
  wit_bindgen::generate!({
    world: "ecosystem",
    path: "../../../../../doup_wit",
    default_bindings_module: "crate::bindings",
  });
}

use bindings::doup_go::plugin::host_api::{self, RunError, RunRequest};
use bindings::doup_go::plugin::types::ErrorKind;
use bindings::*;
use std::io::Write;
use std::sync::OnceLock;

static CONFIG: OnceLock<serde_json::Value> = OnceLock::new();

struct Probe;

impl Guest for Probe {
  fn configure(config: String) -> Result<(), GuestError> {
    let value: serde_json::Value =
      serde_json::from_str(&config).map_err(|err| error(ErrorKind::InvalidConfig, "invalid config", vec![err.to_string()]))?;
    if value["reject"] == true {
      return Err(error(ErrorKind::InvalidConfig, "rejected by the probe", vec!["first cause".into(), "second cause".into()]));
    }
    if value["probe_io"] == true {
      // The host discards stdio until configure has returned, its tests check nothing arrived.
      let _ = std::io::stdout().write_all(b"configure\n").and_then(|()| std::io::stdout().flush());
      if std::fs::read_dir("/workspace").is_ok() {
        return Err(error(ErrorKind::Other, "configure had I/O", vec!["/workspace".to_string()]));
      }
    }
    CONFIG.set(value).map_err(|_| error(ErrorKind::InvalidConfig, "already configured", vec![]))
  }

  async fn discover_deps() -> Result<Vec<Dependency>, GuestError> {
    let content = std::fs::read_to_string("/workspace/deps.txt")
      .map_err(|err| error(ErrorKind::Io, "failed to read deps.txt", vec![err.to_string()]))?;
    let mut deps: Vec<Dependency> = content
      .lines()
      .filter_map(|line| line.split_once('='))
      .map(|(name, version)| dependency(name, version))
      .collect();
    let write = match std::fs::write("/workspace/.write-probe", "x") {
      Ok(()) => "allowed".to_string(),
      Err(_) => "denied".to_string(),
    };
    deps.push(dependency("write-probe", &write));
    Ok(deps)
  }

  async fn lookup_versions(dependency: Dependency) -> Result<Option<Versions>, GuestError> {
    let url = dependency.registry.unwrap_or_default();
    let response = wasi_fetch::Client::new()
      .get(&url)
      .header("Authorization", format!("Bearer {}", dependency.current_version))
      .send()
      .await
      .map_err(|err| error(ErrorKind::Http, &format!("GET {url} failed"), vec![format!("{err:?}")]))?;
    let status = response.status().as_u16();
    let body = response
      .into_body()
      .text()
      .await
      .map_err(|err| error(ErrorKind::Http, "failed to read the body", vec![format!("{err:?}")]))?;
    Ok(Some(Versions { next: status.to_string(), latest: Some(body) }))
  }

  async fn fetch_release_notes(_dependency: Dependency, to: String) -> Result<Vec<ReleaseNote>, GuestError> {
    match to.as_str() {
      "trap" => panic!("the probe trapped as asked"),
      "unsupported" => return Err(error(ErrorKind::Unsupported, "not implemented", vec![])),
      "stdio" => {
        println!("probe stdout");
        eprintln!("probe stderr");
      }
      _ => {}
    }
    Ok(vec![ReleaseNote { version: to, url: String::new(), body: host_api::host_version() }])
  }

  async fn apply_updates(dependency: Dependency, to: String) -> Result<(), GuestError> {
    std::fs::write(format!("/workspace/{}", dependency.name), &to)
      .map_err(|err| error(ErrorKind::Io, "failed to write the workspace", vec![err.to_string()]))?;
    std::fs::write("/container-init/run.sh", &dependency.current_version)
      .map_err(|err| error(ErrorKind::Io, "failed to write /container-init", vec![err.to_string()]))?;
    let Some(image) = dependency.registry else { return Ok(()) };
    let output = host_api::run(RunRequest {
      image,
      entrypoint: None,
      command: vec!["sh".into(), "/container-init/run.sh".into()],
      env: vec![("GREETING".into(), "hello".into())],
      working_dir: None,
    })
    .await
    .map_err(|err| error(ErrorKind::Container, "run failed", vec![run_error(&err)]))?;
    std::fs::write("/workspace/run.stdout", output.stdout)
      .map_err(|err| error(ErrorKind::Io, "failed to write run.stdout", vec![err.to_string()]))
  }
}

fn dependency(name: &str, version: &str) -> Dependency {
  Dependency {
    name: name.to_string(),
    registry: None,
    occurrences: vec![Occurrence {
      manifest_path: "deps.txt".into(),
      lock_path: None,
      current_version: version.to_string(),
      locked_version: None,
    }],
    current_version: version.to_string(),
  }
}

fn run_error(err: &RunError) -> String {
  match err {
    RunError::NotPermitted => "not-permitted".to_string(),
    RunError::InvalidRequest(message) => format!("invalid-request: {message}"),
    RunError::Runtime(message) => format!("runtime: {message}"),
    RunError::Exited(exit) => format!("exited: code={:?} stdout={} stderr={}", exit.code, exit.stdout, exit.stderr),
  }
}

fn error(kind: ErrorKind, message: &str, causes: Vec<String>) -> GuestError {
  GuestError { kind, message: message.to_string(), causes }
}

export!(Probe);
