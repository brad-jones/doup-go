///|
test "to_guest_error flattens the causes, outermost first" {
  let err = @src.PluginError(
    kind=IO,
    message="outer",
    cause=Some(
      @src.PluginError(
        kind=OTHER,
        message="middle",
        cause=Some(Failure("inner")),
      ),
    ),
  )
  let guest = @src.to_guest_error(err)
  assert_eq(guest.kind, IO)
  assert_eq(guest.message, "outer")
  assert_eq(guest.causes.length(), 2)
  assert_eq(guest.causes[0], "middle")
  assert_true(guest.causes[1].contains("inner"))
}

///|
test "to_guest_error makes any other error other" {
  let guest = @src.to_guest_error(Failure("boom"))
  assert_eq(guest.kind, OTHER)
  assert_true(guest.message.contains("boom"))
  assert_eq(guest.causes, [])
}

///|
test "unsupported is unsupported" {
  let guest = @src.to_guest_error(@src.unsupported("apply-updates"))
  assert_eq(guest.kind, UNSUPPORTED)
  assert_eq(guest.message, "apply-updates is not implemented")
}

///|
/// The error `f` raises, failing the test when it doesn't.
fn raised(f : () -> Unit raise) -> Error raise {
  try f() catch {
    err => err
  } noraise {
    _ => fail("expected an error")
  }
}
