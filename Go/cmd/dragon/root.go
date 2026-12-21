package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// app is what every command reads: the context, where it writes, and the global flags.
type app struct {
	ctx context.Context
	out io.Writer
	err io.Writer
	o   options
}

// command is a noun or a verb that adds itself to the root. A new one lives in its own
// file and calls register, so the root never changes when a command is added.
type command func(*app, *cobra.Command)

var commands []command

func register(c command) {
	commands = append(commands, c)
}

func newApp(ctx context.Context, out io.Writer) *app {
	return &app{ctx: ctx, out: out, err: io.Discard}
}

// root is the cobra tree today's commands plug into. The prompt is the root's own run:
// any words that are not a command are the prompt, as they were with the hand parser.
func (a *app) root() *cobra.Command {
	var r *cobra.Command
	r = &cobra.Command{
		Use:           `dragon ["prompt"]`,
		Short:         "Dragon Rider on the command line",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ArbitraryArgs,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := checkGlobalFlags(&a.o); err != nil {
				return err
			}
			if cmd == r || cmd.Name() == "create" {
				if err := checkPrintFlags(&a.o); err != nil {
					return err
				}
			}
			// config and its profiles read and write the file themselves.
			if !inConfig(cmd) {
				if err := applyProfile(&a.o, cmd.Name() == "login" && cmd.Parent() != nil && cmd.Parent().Name() == "auth"); err != nil {
					return err
				}
			}
			if a.o.output == "" {
				c, err := readConfig()
				if err != nil {
					return err
				}
				name, _ := c.choice(a.o.profile, os.Getenv)
				chosen := c.resolve("output", name, "", os.Getenv)
				a.o.output = chosen.value
				if chosen.from == "default" && a.o.output == "table" && !terminalAvailable() {
					a.o.output = "json"
				}
			}
			if a.o.output == "json" {
				a.o.json = true
			}
			return checkMode(a.o.mode)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !a.o.cont && a.o.resume == "" && !a.o.print && !a.o.detach {
				return a.pick()
			}
			return a.create(args)
		},
	}
	r.SetOut(a.out)
	r.SetErr(a.err)
	r.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return &exit{code: exitError, msg: err.Error() + "\nSee: dragon --help"}
	})
	r.CompletionOptions.DisableDefaultCmd = true
	r.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		fmt.Fprint(cmd.OutOrStdout(), helpText(cmd))
	})
	flags := r.PersistentFlags()
	flags.StringVar(&a.o.folder, "folder", "", "work in this folder, not the one of the current directory")
	flags.StringVar(&a.o.profile, "profile", "", "the profile of config.json, else the current one")
	flags.StringVar(&a.o.machine, "machine", "", "the folder's machine, when it is not this computer")
	flags.StringVar(&a.o.control, "control", "", "the control plane, when this terminal is paired with several")
	flags.StringVarP(&a.o.output, "output", "o", "", "table, json, yaml or id (default: table on a terminal, json in a pipe)")
	flags.StringArrayVar(&a.o.filters, "filter", nil, "server filter key=value; may repeat")
	flags.Int64Var(&a.o.limit, "limit", 20, "rows per page (1 to 100)")
	flags.BoolVar(&a.o.yes, "yes", false, "confirm a destructive command")
	flags.BoolVar(&a.o.all, "all", false, "every page, archived sessions too")
	flags.BoolVarP(&a.o.cont, "continue", "c", false, "continue the newest session here (with a prompt)")
	flags.StringVarP(&a.o.resume, "resume", "r", "", "continue one session, by id or title")
	flags.StringVar(&a.o.runtime, "runtime", "", "the runtime a new session starts on (Auto by default)")
	flags.StringVar(&a.o.mode, "mode", "", "the permission a new session starts at: plan, ask, approve-for-me or bypass-permissions")
	flags.BoolVarP(&a.o.print, "print", "p", false, "start here, follow the turn, print the last reply")
	flags.BoolVar(&a.o.noInput, "no-input", false, "do not prompt for a session; bare dragon needs a terminal")
	flags.BoolVar(&a.o.detach, "detach", false, "start a session here, print its id and exit")
	flags.BoolVar(&a.o.json, "json", false, "one JSON object per line: the session first, the end last")
	flags.StringVar(&a.o.onAsk, "on-ask", "", "a card waits: wait on any client, or fail with exit 3")
	flags.DurationVar(&a.o.timeout, "timeout", 0, "end with exit 4 after this long (as 10m); the session goes on")
	flags.BoolVar(&debug, "debug", false, "when the control plane cannot be reached, its whole error too")
	for _, c := range commands {
		c(a, r)
	}
	return r
}

// run executes one line of words as cobra does, so tests and main share the tree.
func run(ctx context.Context, args []string, w io.Writer) error {
	return runTo(ctx, args, w, io.Discard)
}

func runTo(ctx context.Context, args []string, w, errOut io.Writer) error {
	a := newApp(ctx, w)
	a.err = errOut
	r := a.root()
	r.SetArgs(args)
	return r.Execute()
}

// parse reads the global flags without running a command. Cobra keeps the words that are
// not flags, here including a command word, as pflag's interspersed positional arguments.
func parse(args []string) (options, []string, error) {
	a := newApp(context.Background(), io.Discard)
	r := a.root()
	if err := r.ParseFlags(args); err != nil {
		return options{}, nil, &exit{code: exitError, msg: err.Error() + "\nSee: dragon --help"}
	}
	return a.o, r.Flags().Args(), nil
}

// helpText is the wireframe's help layout, filled with the commands registered today.
func helpText(c *cobra.Command) string {
	var b strings.Builder
	b.WriteString("Dragon Rider on the command line. Works in the folder of this directory.\n\n")
	b.WriteString("USAGE\n")
	if c == c.Root() {
		b.WriteString("  dragon [\"prompt\"]            choose a recent session in this folder, or start one\n")
		b.WriteString("  dragon <command> [flags]     run one of the commands below\n\n")
	} else {
		fmt.Fprintf(&b, "  %s%s\n\n", c.CommandPath(), strings.TrimPrefix(c.Use, c.Name()))
		fmt.Fprintf(&b, "%s\n\n", c.Short)
	}
	if len(c.Commands()) > 0 {
		b.WriteString("COMMANDS\n")
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" {
				continue
			}
			fmt.Fprintf(&b, "  %-12s %s\n", sub.Name(), sub.Short)
		}
		b.WriteString("\n")
	}
	b.WriteString("GLOBAL FLAGS\n")
	b.WriteString(c.Root().PersistentFlags().FlagUsages())
	if c == c.Root() {
		b.WriteString("\nEXAMPLES\n")
		b.WriteString("  $ dragon \"fix the flaky test\"\n")
		b.WriteString("  $ dragon sessions list --all\n")
		b.WriteString("  $ dragon sessions create --detach \"Fix the login redirect\"\n")
		b.WriteString("  $ dragon -p \"summarise the diff\" --on-ask=fail\n\n")
		b.WriteString("Run 'dragon <command> --help' for more.\n")
	}
	return b.String()
}

// inConfig is whether cmd is dragon config or one of its verbs.
func inConfig(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "config" && c.Parent() == c.Root() {
			return true
		}
	}
	return false
}
