///|
test "parse ignores unknown keys" {
  let config = @src.Config::parse(
    "{\"other_plugin\": true, \"moonbit_example_mock_deps\": {\"left-pad\": \"1.3.0\"}}",
  )
  assert_eq(config.mock_deps, Some({ "left-pad": "1.3.0" }))
}

///|
test "parse defaults to no mocked dependencies" {
  assert_eq(@src.Config::parse("{}").mock_deps, None)
  assert_eq(
    @src.Config::parse("{\"moonbit_example_mock_deps\": null}").mock_deps,
    None,
  )
}

///|
test "parse rejects invalid configs" {
  for
    raw in [
      "not json", "[]", "{\"moonbit_example_mock_deps\": [\"left-pad\"]}", "{\"moonbit_example_mock_deps\": {\"left-pad\": 1}}",
      "{\"moonbit_example_mock_deps\": {\"left-pad\": \"\"}}", "{\"moonbit_example_mock_deps\": {\"\": \"1.0.0\"}}",
    ] {
    let err = raised(() => ignore(@src.Config::parse(raw)))
    assert_eq(@src.to_guest_error(err).kind, INVALID_CONFIG)
  }
}

///|
test "parse wraps the parser's error" {
  let err = raised(() => ignore(@src.Config::parse("not json")))
  let guest = @src.to_guest_error(err)
  assert_eq(guest.message, "the config is not a valid JSON object")
  assert_eq(guest.causes.length(), 1)
}
