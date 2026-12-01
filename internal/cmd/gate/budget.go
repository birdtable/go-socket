package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// budgets is the file each tier's budget is a row of, and budgetRow the shape of a row.
const (
	budgets   = "gate/budgets.yaml"
	budgetRow = `^(?P<id>[a-z-]+): *(?P<limit>[0-9]+) *$`
)

// budget holds the tier -tier to its budget with the program after --, hatch budget: its seconds
// since -start, the 1-minute load -load read before it, on a host of the kind -host names
// (GOOS-GOARCH). hatch holds no policy, so each value is named here: the row's shape, which row a
// kind of host takes, the load that forgives an overrun and the words.
func (g gate) budget(args []string) int {
	set := g.flags("budget")
	tier := set.String("tier", "", "the tier, pre-commit or release")
	start := set.String("start", "", "the second the tier started, as Unix time")
	load := set.String("load", "", "the 1-minute load read before the tier, or empty")
	host := set.String("host", "", "the kind of host, as GOOS-GOARCH")
	if set.Parse(args) != nil {
		return 2
	}
	prog, ok := g.program("budget", set)
	if !ok {
		return 2
	}
	if *tier != "pre-commit" && *tier != "release" {
		fmt.Fprintf(g.stderr, "budget: TIER is '%s', and wants pre-commit or release\n", *tier)
		return 1
	}
	since, err := strconv.ParseInt(*start, 10, 64)
	if err != nil {
		fmt.Fprintf(g.stderr, "budget: START is '%s', and wants the second the tier started, as Unix time\n", *start)
		return 1
	}
	hosts, err := os.ReadFile(budgets)
	if err != nil {
		fmt.Fprintf(g.stderr, "budget: %v, and the budgets are read from it\n", err)
		return 1
	}
	row := budgetRowFor(*tier, *host, g.getenv("GITHUB_ACTIONS") != "", string(hosts))
	if row == "" {
		fmt.Fprintf(g.stdout, "%s took %d s; no budget for this kind of host (%s), so none applies\n", *tier, time.Now().Unix()-since, *host)
		return 0
	}
	argv := append(prog, budgetArgs(*tier, row, *start, *load)...)
	return g.code("budget", g.command(nil, argv...).Run())
}

// budgetRowFor is the row of gate/budgets.yaml, whose text is file, a tier takes on a host of the
// kind host names, under GitHub Actions where actions is true: its own budget where the file
// names the host and no CI runs it, release's session budget for a release run off CI on
// linux-amd64 or windows-amd64, and none, empty, anywhere else.
func budgetRowFor(tier, host string, actions bool, file string) string {
	if actions {
		return ""
	}
	for line := range strings.Lines(file) {
		if rest, ok := strings.CutPrefix(line, "host: "); ok && strings.TrimRight(rest, " \t\r\n\v\f") == host {
			return tier + "-budget"
		}
	}
	if tier == "release" && (host == "linux-amd64" || host == "windows-amd64") {
		return "release-budget-session"
	}
	return ""
}

// budgetArgs is what hatch budget takes after its name for tier, held to row since start, the
// pre-commit forgiven by a load above 15 read before it, load, where one was read.
func budgetArgs(tier, row, start, load string) []string {
	args := []string{"--budgets", budgets, "--row", budgetRow, "--tier", row, "--since", start}
	if tier == "pre-commit" {
		args = append(args, "--window", "1", "--limit", "15", "--loaded-when", "before", "--noun", "the "+tier, "--excused", "the load forgives it")
		if load != "" {
			args = append(args, "--load-before", load)
		}
	}
	return append(args, "--advice", "gate/budgets.yaml has the tier's floor beside its budget")
}
