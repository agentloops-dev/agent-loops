package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/agentloops-dev/agent-loops/Go/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(func(a *app, root *cobra.Command) {
		machines := &cobra.Command{Use: "machines", Short: "machines on this control plane"}
		machines.AddCommand(&cobra.Command{
			Use: "list", Short: "list machines", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return a.machineList() },
		})
		machines.AddCommand(&cobra.Command{
			Use: "get <name>", Short: "get one machine by name or id", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return a.machineGet(args[0]) },
		})
		root.AddCommand(machines)
	})
}

// machinePages asks the control plane for bounded pages. A name can be on any page.
func machinePages(ctx context.Context, c caller) ([]wire.ControlMachine, error) {
	limit := int64(200)
	q := wire.MachineListQuery{Limit: &limit}
	var rows []wire.ControlMachine
	for len(rows) < 10000 {
		r, err := c.Call(ctx, "", "machines/list", q)
		if err != nil {
			return nil, err
		}
		var page wire.MachineList
		if err := json.Unmarshal(r, &page); err != nil {
			return nil, err
		}
		rows = append(rows, page.Machines...)
		if page.Next == nil || *page.Next == "" {
			return rows, nil
		}
		q.Cursor = page.Next
	}
	return rows, nil
}

func (a *app) machineRows() ([]wire.ControlMachine, error) {
	s, err := dial(a.ctx, &a.o)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	rows, err := machinePages(a.ctx, s)
	if err != nil {
		return nil, unreachable(a.o.controlName, err)
	}
	return rows, nil
}

func (a *app) machineList() error {
	rows, err := a.machineRows()
	if err != nil {
		return err
	}
	if a.o.json {
		return json.NewEncoder(a.out).Encode(rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.err, "No machines on this control plane.")
		return nil
	}
	fmt.Fprintln(a.out, "NAME\tSTATE\tREACH\tPLATFORM\tVERSION")
	for i := range rows {
		m := &rows[i]
		fmt.Fprintf(a.out, "%s\t%s\t%s\t%s\t%s\n", m.Name, m.State, m.Reach, m.Platform, m.Version)
	}
	return nil
}

func (a *app) machineGet(name string) error {
	rows, err := a.machineRows()
	if err != nil {
		return err
	}
	var matches []*wire.ControlMachine
	for i := range rows {
		m := &rows[i]
		if strings.EqualFold(m.Name, name) || strings.EqualFold(string(m.ID), name) || m.MachineID != nil && strings.EqualFold(*m.MachineID, name) {
			matches = append(matches, m)
		}
	}
	if len(matches) == 0 {
		return &exit{code: exitError, msg: fmt.Sprintf("No machine %q on this control plane.\nSee them: dragon machines list", name)}
	}
	if len(matches) > 1 {
		return &exit{code: exitError, msg: fmt.Sprintf("%d machines are named %q: use an id from dragon machines list --json", len(matches), name)}
	}
	m := matches[0]
	if a.o.json {
		return json.NewEncoder(a.out).Encode(m)
	}
	return printMachine(a.out, m)
}

func printMachine(w io.Writer, m *wire.ControlMachine) error {
	_, err := fmt.Fprintf(w, "Name: %s\nID: %s\nState: %s\nReach: %s\nPlatform: %s\nVersion: %s\n", m.Name, m.ID, m.State, m.Reach, m.Platform, m.Version)
	return err
}
