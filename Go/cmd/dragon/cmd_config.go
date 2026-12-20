package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		cfg := &cobra.Command{
			Use:   "config",
			Short: "defaults and profiles",
			Args:  cobra.ArbitraryArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return &exit{code: exitError, msg: "dragon config <get|set|unset|list|profiles>"}
			},
		}
		cfg.AddCommand(&cobra.Command{
			Use:   "get <key>",
			Short: "a default's value in the current profile (" + strings.Join(configKeys, ", ") + ")",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return a.configGet(args[0]) },
		})
		cfg.AddCommand(&cobra.Command{
			Use:   "set <key> <value>",
			Short: "set a default in the current profile",
			Args:  cobra.ExactArgs(2),
			RunE:  func(cmd *cobra.Command, args []string) error { return a.configSet(args[0], args[1]) },
		})
		cfg.AddCommand(&cobra.Command{
			Use:   "unset <key>",
			Short: "remove a default from the current profile",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return a.configSet(args[0], "") },
		})
		cfg.AddCommand(&cobra.Command{
			Use:   "list",
			Short: "every key, its value and where the value comes from",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, args []string) error { return a.configList() },
		})
		profiles := &cobra.Command{
			Use:   "profiles",
			Short: "list the profiles, or choose the current one",
			Args:  cobra.ArbitraryArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return &exit{code: exitError, msg: "dragon config profiles <list|use <name>>"}
			},
		}
		profiles.AddCommand(&cobra.Command{
			Use:   "list",
			Short: "the profiles, with * on the current one",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, args []string) error { return a.profilesList() },
		})
		profiles.AddCommand(&cobra.Command{
			Use:   "use <name>",
			Short: "make this profile the current one",
			Args:  cobra.ExactArgs(1),
			RunE:  func(cmd *cobra.Command, args []string) error { return a.profilesUse(args[0]) },
		})
		cfg.AddCommand(profiles)
		root.AddCommand(cfg)
	})
}

func checkKey(key string) error {
	if !slices.Contains(configKeys, key) {
		return &exit{code: exitError, msg: fmt.Sprintf("%q is not a key. The keys: %s.", key, strings.Join(configKeys, ", "))}
	}
	return nil
}

// current is the config and the name of the profile this run uses.
func (a *app) current() (*config, string, error) {
	c, err := readConfig()
	if err != nil {
		return nil, "", err
	}
	name, _ := c.choice(a.o.profile, os.Getenv)
	if !c.has(name) {
		return nil, "", c.unknown(name)
	}
	return c, name, nil
}

func (a *app) configGet(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	c, name, err := a.current()
	if err != nil {
		return err
	}
	fmt.Fprintln(a.out, c.resolve(key, name, a.flagFor(key), os.Getenv).value)
	return nil
}

// flagFor is the flag the person gave for a key on this line.
func (a *app) flagFor(key string) string {
	switch key {
	case "machine":
		return a.o.machine
	case "runtime":
		return a.o.runtime
	}
	return ""
}

func (a *app) configSet(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if key == "output" && value != "" && !slices.Contains(outputs, value) {
		return &exit{code: exitError, msg: fmt.Sprintf("%q is not an output. The outputs: %s.", value, strings.Join(outputs, ", "))}
	}
	c, name, err := a.current()
	if err != nil {
		return err
	}
	if c.Profiles == nil {
		c.Profiles = map[string]profile{}
	}
	p := c.Profiles[name]
	p.set(key, value)
	c.Profiles[name] = p
	if c.Profile == "" {
		c.Profile = name
	}
	if err := c.write(); err != nil {
		return err
	}
	if value == "" {
		fmt.Fprintf(a.err, "%s unset (profile %s)\n", key, name)
	} else {
		fmt.Fprintf(a.err, "%s = %s (profile %s)\n", key, value, name)
	}
	return nil
}

func (a *app) configList() error {
	c, name, err := a.current()
	if err != nil {
		return err
	}
	_, from := c.choice(a.o.profile, os.Getenv)
	return writeTable(a.out, []string{"KEY", "VALUE", "FROM"}, func(row func(...string)) {
		row("profile", name, string(from))
		for _, key := range configKeys {
			r := c.resolve(key, name, a.flagFor(key), os.Getenv)
			v := r.value
			if v == "" {
				v = "-"
			}
			row(key, v, string(r.from))
		}
	})
}

// controlOf is the control plane a profile names, as a host name; the default profile
// with none names hosts.json's default.
func controlOf(c *config, h *hosts, name string) string {
	u := c.Profiles[name].Control
	if u == "" && name == defaultProfile {
		u = h.Default
	}
	if u == "" {
		return "-"
	}
	return hostOf(u)
}

func (a *app) profilesList() error {
	c, name, err := a.current()
	if err != nil {
		return err
	}
	h, err := readHosts()
	if err != nil {
		return &exit{code: exitError, msg: err.Error()}
	}
	return writeTable(a.out, []string{" NAME", "CONTROL PLANE"}, func(row func(...string)) {
		for _, n := range c.names() {
			mark := " "
			if n == name {
				mark = "*"
			}
			row(mark+" "+n, controlOf(c, h, n))
		}
	})
}

func (a *app) profilesUse(name string) error {
	c, err := readConfig()
	if err != nil {
		return err
	}
	if !c.has(name) {
		return c.unknown(name)
	}
	h, err := readHosts()
	if err != nil {
		return &exit{code: exitError, msg: err.Error()}
	}
	c.Profile = name
	if err := c.write(); err != nil {
		return err
	}
	fmt.Fprintf(a.err, "Profile: %s (%s)\n", name, controlOf(c, h, name))
	return nil
}

// writeTable prints a table with its header, columns two spaces apart.
func writeTable(w io.Writer, head []string, fill func(row func(...string))) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	fill(func(cells ...string) { fmt.Fprintln(tw, strings.Join(cells, "\t")) })
	return tw.Flush()
}
