package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/winkidney/agent-workbench/internal/workbench"
)

// Standing approvals (docs/architecture.md#standing-approvals): what was approved, and rules to propose.

const approvalsUsage = `usage:
  magi-dock approvals log [--days 7]
  magi-dock approvals suggest

log lists the approvals of the last days, with the session's agent
(claude, codex, agy; - for a routine): by a rule of shared/approvals.toml
(its id), by agy's Plan with Auto (agy-plan-auto) or Full access
(agy-full-access), or by hand. suggest prints, as [[rule]] tables, what
was approved by hand three times or more in the last 7 days and no rule
allows yet, leaving out agy's requests (no rule matches them yet): rules
to propose to the user, never to add unasked.
`

func approvalsCommand(args []string) error {
	if len(args) == 0 || (args[0] != "log" && args[0] != "suggest") {
		fmt.Fprint(os.Stderr, approvalsUsage)
		return errors.New("approvals: log or suggest")
	}
	action := args[0]
	flags := flag.NewFlagSet("approvals "+action, flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, approvalsUsage) }
	dataDir := workbench.Getenv(workbench.EnvDataDir)
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	flags.StringVar(&dataDir, "data-dir", dataDir, "the workbench's data directory")
	days := 7
	if action == "log" {
		flags.IntVar(&days, "days", 7, "how many days back")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	c, err := newLocalClient(dataDir)
	if err != nil {
		return err
	}
	if action == "suggest" {
		var out struct{ TOML string }
		if err := c.call("GET", "approvals/suggest", nil, &out); err != nil {
			return err
		}
		if out.TOML == "" {
			fmt.Println("Nothing approved by hand three times or more in the last 7 days that no rule allows.")
			return nil
		}
		fmt.Print(out.TOML)
		return nil
	}
	var list []workbench.ApprovalLog
	if err := c.call("GET", "approvals/log?days="+strconv.Itoa(days), nil, &list); err != nil {
		return err
	}
	for _, e := range list {
		by := "by hand"
		switch e.Rule {
		case "":
		case workbench.AgyPlanAutoRule, workbench.AgyFullAccessRule:
			by = e.Rule
		default:
			by = "rule " + e.Rule
		}
		agent := e.Agent
		if agent == "" {
			agent = "-"
		}
		fmt.Printf("%s  %-8s %-6s %-16s %s  %s\n", e.Time, e.Kind, agent, by, e.Tool, e.Detail)
	}
	if len(list) == 0 {
		fmt.Printf("No approvals in the last %d days.\n", days)
	}
	return nil
}
