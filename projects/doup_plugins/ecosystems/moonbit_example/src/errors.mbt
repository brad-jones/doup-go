///|
/// An error the host is told the kind of, see `to_guest_error`. `cause` is what it wraps, if anything.
pub(all) suberror PluginError {
  PluginError(kind~ : @types.ErrorKind, message~ : String, cause~ : Error?)
}

///|
/// The error of an optional export the plugin doesn't implement.
pub fn unsupported(name : String) -> PluginError {
  PluginError(
    kind=UNSUPPORTED,
    message="\{name} is not implemented",
    cause=None,
  )
}

///|
/// Flattens `err` into the WIT guest-error every export returns. Its kind & message are those of `err` when it's a
/// `PluginError` (`other` & `err` itself otherwise) & its causes the messages of what that wraps, outermost first.
pub fn to_guest_error(err : Error) -> @types.GuestError {
  guard err is PluginError(kind~, message~, cause~) else {
    return { kind: OTHER, message: err.to_string(), causes: [], }
  }
  let causes = []
  for next = cause; next is Some(inner); {
    match inner {
      PluginError(message~, cause~, ..) => {
        causes.push(message)
        continue cause
      }
      // Any other error's message already holds everything it wraps.
      other => {
        causes.push(other.to_string())
        break
      }
    }
  }
  { kind, message, causes, }
}
