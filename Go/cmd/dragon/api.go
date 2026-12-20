package main

// dragon api calls any wire method with its params as they are and prints the result as
// JSON, as gh api does (#6695). It is the same client as every other command: the pairing,
// the machine lock and the control plane's checks of the method and its confirmation are
// the ones that already apply, and this file adds no transport of its own.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/internal/machine"
	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		root.AddCommand(&cobra.Command{
			Use:   "api <method> ['<json>'|-]",
			Short: "call any wire method with its params as they are; --machine for a machine's own",
			Long: "Call one wire method and write its result as JSON on standard output. The params are\n" +
				"JSON as one word, or - for standard input. With --machine the method goes to that\n" +
				"machine; with none it goes to the control plane. This terminal can do no more than the\n" +
				"other commands: a method that its pairing may not call is refused.",
			Example: "  dragon api machines/list\n" +
				"  dragon api --machine mini daemon/ping\n" +
				"  echo '{\"folder\":\"file:///tmp/x/\"}' | dragon api --machine mini folders/add -",
			Args: cobra.RangeArgs(1, 2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return apiCall(a.ctx, a.out, os.Stdin, &a.o, args)
			},
		})
	})
}

// apiParams is the params word: JSON itself, or - for the JSON on stdin. It says an error
// before any call, so a typo changes nothing.
func apiParams(args []string, stdin io.Reader) (json.RawMessage, error) {
	if len(args) < 2 {
		return nil, nil
	}
	text := []byte(args[1])
	if args[1] == "-" {
		b, err := io.ReadAll(io.LimitReader(stdin, stdinLimit+1))
		if err != nil {
			return nil, &exit{code: exitError, msg: fmt.Sprintf("Could not read the params from stdin: %v", err)}
		}
		if len(b) > stdinLimit {
			return nil, &exit{code: exitError, msg: "The params on stdin are over 1 MB."}
		}
		text = b
	}
	text = bytes.TrimSpace(text)
	if len(text) == 0 {
		return nil, nil
	}
	if !json.Valid(text) {
		return nil, &exit{code: exitError, msg: "The params are not JSON.\nUsage: dragon api <method> ['<json>'|-]"}
	}
	return json.RawMessage(text), nil
}

func apiCall(ctx context.Context, w io.Writer, stdin io.Reader, o *options, args []string) error {
	method := args[0]
	if method == "" || strings.ContainsAny(method, " \t\n") {
		return &exit{code: exitError, msg: "The method is a name as machines/list.\nUsage: dragon api <method> ['<json>'|-]"}
	}
	params, err := apiParams(args, stdin)
	if err != nil {
		return err
	}
	s, err := dial(ctx, o)
	if err != nil {
		return err
	}
	defer s.Close()
	return api(ctx, w, s, o, method, params)
}

// api is one call, to the machine --machine names or to the control plane.
func api(ctx context.Context, w io.Writer, c caller, o *options, method string, params json.RawMessage) error {
	host := ""
	if o.machine != "" {
		list, err := machines(ctx, c)
		if err != nil {
			return unreachable(o.controlName, err)
		}
		m, err := pickMachine(list, o.machine, machine.ID(), "")
		if err != nil {
			return err
		}
		host = string(m.ID)
	}
	var p any
	if params != nil {
		p = params
	}
	r, err := c.Call(ctx, host, method, p)
	if err != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("%s: %s", method, reason(err)) + debugLine(err)}
	}
	return printResult(w, r)
}

// printResult writes the result as indented JSON; a method with no result writes null.
func printResult(w io.Writer, r json.RawMessage) error {
	r = bytes.TrimSpace(r)
	if len(r) == 0 {
		_, err := fmt.Fprintln(w, "null")
		return err
	}
	var b bytes.Buffer
	if err := json.Indent(&b, r, "", "  "); err != nil {
		return &exit{code: exitError, msg: fmt.Sprintf("The reply is not JSON: %v", err)}
	}
	b.WriteByte('\n')
	_, err := w.Write(b.Bytes())
	return err
}
