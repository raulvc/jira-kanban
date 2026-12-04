// Command jira-kanban displays a Jira board as an interactive terminal kanban.
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/raulvc/jira-kanban/internal/config"
	"github.com/raulvc/jira-kanban/internal/debug"
	"github.com/raulvc/jira-kanban/internal/jira"
	"github.com/raulvc/jira-kanban/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	debugFlag := flag.Bool("debug", false, "enable verbose debug logging")
	boardFlag := flag.Int("board", 0, "board ID override")
	mineFlag := flag.Bool("mine", false, "start with only my issues")
	groupFlag := flag.Bool("group-epic", false, "start grouped by epic")
	qfFlag := flag.String("quick-filter", "", "start with this board quick filter (name or id)")
	flag.Parse()

	logPath, err := debug.Init(*debugFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	} else if *debugFlag {
		fmt.Fprintf(os.Stderr, "  Debug log: %s\n", logPath)
	}

	cfgFile, err := config.Path()
	if err != nil {
		return err
	}

	cfg, err := config.Load(cfgFile)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading config: %w", err)
	}

	// Apply board flag overrides: --board flag takes priority, then positional arg.
	if *boardFlag > 0 {
		cfg.BoardID = *boardFlag
	}
	parseBoardArgs(&cfg, flag.Args())

	if err := config.Ensure(&cfg, func() error {
		client := jira.NewClient(cfg.BaseURL, cfg.Email, cfg.APIToken)
		return client.Ping(cfg.BoardID)
	}); err != nil {
		return err
	}

	client := jira.NewClient(cfg.BaseURL, cfg.Email, cfg.APIToken)

	// Eagerly fetch account ID so sync can query recent activity.
	if me, err := client.GetCurrentUser(); err == nil {
		client.AccountID = me.AccountID
	}

	data, fromCache, err := client.FetchBoard(cfg.BoardID, printProgress)
	if err != nil {
		fmt.Fprintln(os.Stderr)
		return err
	}
	clearProgress()

	opts := ui.Options{Mine: *mineFlag, GroupEpic: *groupFlag, QuickFilter: cfg.QuickFilter}
	if *qfFlag != "" {
		filters, err := client.FetchQuickFilters(cfg.BoardID)
		if err != nil {
			return err
		}
		qf, ok := jira.MatchQuickFilter(filters, *qfFlag)
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown quick filter %q, available:\n", *qfFlag)
			for _, f := range filters {
				fmt.Fprintf(os.Stderr, "  %d  %s\n", f.ID, f.Name)
			}
			os.Exit(2)
		}
		opts.QuickFilter = qf.Name
	}

	return ui.Run(client, cfg.BoardID, data, cfg.BaseURL, fromCache, opts)
}

const barWidth = 30

func printProgress(p jira.Progress) {
	label := "Syncing changes"
	if p.Cold {
		label = "First run — building cache"
	}

	if p.Total == 0 {
		fmt.Fprintf(os.Stderr, "\r  %s…", label)
		return
	}

	pct := p.Fetched * 100 / p.Total
	filled := p.Fetched * barWidth / p.Total
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)

	fmt.Fprintf(os.Stderr, "\r  %s  [%s] %3d%%  %d/%d issues",
		label, bar, pct, p.Fetched, p.Total)
}

func clearProgress() {
	fmt.Fprintf(os.Stderr, "\r%s\r", strings.Repeat(" ", 80))
}

// parseBoardArgs applies positional board ID overrides (when --board was not set).
func parseBoardArgs(cfg *config.Config, args []string) {
	for _, arg := range args {
		if id, err := strconv.Atoi(arg); err == nil && id > 0 {
			cfg.BoardID = id
		}
	}
}