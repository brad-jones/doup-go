// Package probe is what the TinyGo probes share: their config, errors & a minimal wasi:http client.
package probe

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/types"
	outgoinghandler "github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/wasi/http/outgoing-handler"
	httptypes "github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/wasi/http/types"
)

// Config is the probe's config, kept by Configure.
var Config map[string]any

// Configure keeps config, unless it asks to be rejected. With `probe_io` it first tries I/O, which the host mustn't
// grant within configure: it writes to stdout (the host discards it, its tests check that nothing arrived) & fails
// when it can read /workspace/deps.txt.
func Configure(config string) cm.Result[types.GuestError, struct{}, types.GuestError] {
	var value map[string]any
	if err := json.Unmarshal([]byte(config), &value); err != nil {
		return cm.Err[cm.Result[types.GuestError, struct{}, types.GuestError]](
			Error(types.ErrorKindInvalidConfig, "invalid config", err.Error()))
	}
	if value["reject"] == true {
		return cm.Err[cm.Result[types.GuestError, struct{}, types.GuestError]](
			Error(types.ErrorKindInvalidConfig, "rejected by the probe", "first cause", "second cause"))
	}
	if value["probe_io"] == true {
		_, _ = os.Stdout.WriteString("configure\n")
		if _, err := ReadFile("/workspace/deps.txt"); err == nil {
			return cm.Err[cm.Result[types.GuestError, struct{}, types.GuestError]](
				Error(types.ErrorKindOther, "configure had I/O", "/workspace"))
		}
	}
	Config = value
	return cm.OK[cm.Result[types.GuestError, struct{}, types.GuestError]](struct{}{})
}

// Error is a guest-error.
func Error(kind types.ErrorKind, message string, causes ...string) types.GuestError {
	return types.GuestError{Kind: kind, Message: message, Causes: cm.ToList(causes)}
}

// Get sends a GET to url, with `Authorization: Bearer <bearer>` when bearer isn't empty, & reads the whole response.
func Get(url, bearer string) (status int, body string, err error) {
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok {
		return 0, "", fmt.Errorf("not an absolute URL: %s", url)
	}
	authority, path, _ := strings.Cut(rest, "/")

	headers := httptypes.NewFields()
	if bearer != "" {
		// wazy's WASI 0.2 host doesn't implement fields.append (yet), see ../../README.md.
		value := httptypes.FieldValue(cm.ToList([]byte("Bearer " + bearer)))
		headers.Set("authorization", cm.ToList([]httptypes.FieldValue{value}))
	}
	request := httptypes.NewOutgoingRequest(headers)
	request.SetMethod(httptypes.MethodGet())
	request.SetPathWithQuery(cm.Some("/" + path))
	request.SetAuthority(cm.Some(authority))
	if scheme == "https" {
		request.SetScheme(cm.Some(httptypes.SchemeHTTPS()))
	} else {
		request.SetScheme(cm.Some(httptypes.SchemeHTTP()))
	}

	handled := outgoinghandler.Handle(request, cm.None[outgoinghandler.RequestOptions]())
	if handled.IsErr() {
		return 0, "", fmt.Errorf("%s", errorCode(*handled.Err()))
	}
	future := *handled.OK()
	future.Subscribe().Block()
	option := future.Get()
	got := option.Some()
	if got == nil || got.IsErr() {
		return 0, "", fmt.Errorf("the response was already taken")
	}
	if got.OK().IsErr() {
		return 0, "", fmt.Errorf("%s", errorCode(*got.OK().Err()))
	}
	response := *got.OK().OK()

	consumed := response.Consume()
	if consumed.IsErr() {
		return 0, "", fmt.Errorf("the body was already consumed")
	}
	stream := consumed.OK().Stream()
	if stream.IsErr() {
		return 0, "", fmt.Errorf("the body's stream was already taken")
	}
	var data []byte
	for {
		chunk := stream.OK().BlockingRead(64 * 1024)
		if chunk.IsErr() {
			if chunk.Err().Closed() {
				break
			}
			return 0, "", fmt.Errorf("reading the body failed")
		}
		data = append(data, chunk.OK().Slice()...)
	}
	return int(response.Status()), string(data), nil
}

// errorCode describes a wasi:http error-code: its case & internal-error's message.
func errorCode(code httptypes.ErrorCode) string {
	if message := code.InternalError(); message != nil {
		if text := message.Some(); text != nil {
			return "internal-error: " + *text
		}
		return "internal-error"
	}
	return fmt.Sprintf("error-code %d", code.Tag())
}
