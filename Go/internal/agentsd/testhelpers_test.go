package agentsd

import "errors"

// asError is a Go call's error as the wire's.
func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func startParams(dir, runtime string, values map[string]any) map[string]any {
	return map[string]any{"runtimeID": runtime, "cwd": "file://" + dir, "prompt": "hi",
		"startOptions": map[string]any{"values": values, "extraArguments": []string{}}}
}
