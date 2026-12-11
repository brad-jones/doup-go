//! A WASI 0.3 (async) platform plugin that probes what the host grants it, see ../../README.md.

mod bindings {
  wit_bindgen::generate!({
    world: "platform",
    path: "../../../../../doup_wit",
    default_bindings_module: "crate::bindings",
  });
}

use bindings::doup_go::plugin::types::ErrorKind;
use bindings::*;
use std::sync::OnceLock;
use std::sync::atomic::{AtomicI64, Ordering};

static CONFIG: OnceLock<serde_json::Value> = OnceLock::new();

/// Counts the calls into this instance, so the host's tests can tell instances apart.
static CALLS: AtomicI64 = AtomicI64::new(0);

struct Probe;

impl Guest for Probe {
  fn configure(config: String) -> Result<(), GuestError> {
    let value: serde_json::Value =
      serde_json::from_str(&config).map_err(|err| error(ErrorKind::InvalidConfig, "invalid config", vec![err.to_string()]))?;
    if value["reject"] == true {
      return Err(error(ErrorKind::InvalidConfig, "rejected by the probe", vec!["first cause".into(), "second cause".into()]));
    }
    CONFIG.set(value).map_err(|_| error(ErrorKind::InvalidConfig, "already configured", vec![]))
  }

  async fn create_pr(head_branch: String, content: PullRequestContent) -> Result<PullRequest, GuestError> {
    pull_request(0, head_branch, content).await
  }

  async fn update_pr(number: i64, content: PullRequestContent) -> Result<PullRequest, GuestError> {
    pull_request(number, String::new(), content).await
  }

  async fn close_pr(number: i64, comment: Option<String>) -> Result<PullRequest, GuestError> {
    Ok(PullRequest {
      number,
      url: comment.unwrap_or_default(),
      head_branch: String::new(),
      base_branch: String::new(),
      version: String::new(),
      fingerprint: String::new(),
    })
  }

  async fn list_open_prs(head_branch_prefix: String) -> Result<Vec<PullRequest>, GuestError> {
    Ok(vec![listed(1, format!("{head_branch_prefix}one"))])
  }

  async fn list_closed_prs(head_branches: Vec<String>) -> Result<Vec<PullRequest>, GuestError> {
    Ok(head_branches.into_iter().enumerate().map(|(i, branch)| listed(i as i64 + 1, branch)).collect())
  }

  async fn inspect_branches(_head_branch_prefix: String) -> Result<RemoteBranches, GuestError> {
    Err(error(ErrorKind::Unsupported, "inspect-branches is not implemented", vec![]))
  }
}

/// The pull request `content` describes, numbered by how many calls this instance has had unless `number` is given.
/// Its title may ask the probe to trap, fail, or GET the URL in its body (the status is returned as the url).
async fn pull_request(number: i64, head_branch: String, content: PullRequestContent) -> Result<PullRequest, GuestError> {
  let calls = CALLS.fetch_add(1, Ordering::SeqCst) + 1;
  let url = match content.title.as_str() {
    "trap" => panic!("the probe trapped as asked"),
    "fail" => return Err(error(ErrorKind::Other, "failed as asked", vec![])),
    "http" => {
      let response = wasi_fetch::Client::new()
        .get(&content.body)
        .send()
        .await
        .map_err(|err| error(ErrorKind::Http, "GET failed", vec![format!("{err:?}")]))?;
      format!("status:{}", response.status().as_u16())
    }
    _ => format!("calls:{calls}"),
  };
  Ok(PullRequest {
    number: if number == 0 { calls } else { number },
    url,
    head_branch,
    base_branch: content.base_branch,
    version: content.version,
    fingerprint: content.fingerprint,
  })
}

fn listed(number: i64, head_branch: String) -> PullRequest {
  PullRequest {
    number,
    url: String::new(),
    head_branch,
    base_branch: "main".into(),
    version: String::new(),
    fingerprint: String::new(),
  }
}

fn error(kind: ErrorKind, message: &str, causes: Vec<String>) -> GuestError {
  GuestError { kind, message: message.to_string(), causes }
}

export!(Probe);
