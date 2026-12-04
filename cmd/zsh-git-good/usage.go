package main

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/runtime"
	usageledger "github.com/gongahkia/zsh-git-good/internal/usage"
)

func usageCommand(arguments []string) error {
	if len(arguments) > 0 && arguments[0] == "rate" {
		return usageRate(arguments[1:])
	}
	flags, cwd, jsonOutput := commonFlags("usage")
	repo := flags.Bool("repo", false, "current repository only")
	month := flags.String("month", time.Now().UTC().Format(usageledger.MonthFormat), "UTC month (YYYY-MM) or all")
	if err := flags.Parse(arguments); err != nil || flags.NArg() != 0 || (*cwd != "" && !*repo) {
		return errors.New("usage: zsh-git-good usage [--repo [--cwd directory]] [--month YYYY-MM|all] [--json]")
	}
	if *month == "all" {
		*month = ""
	} else if _, err := time.Parse(usageledger.MonthFormat, *month); err != nil {
		return errors.New("use --month YYYY-MM or --month all")
	}
	repository := ""
	if *repo {
		var err error
		repository, err = repositoryID(*cwd)
		if err != nil {
			return err
		}
	}
	dataDir, err := runtime.DataPath()
	if err != nil {
		return err
	}
	report, err := usageledger.Read(usageledger.Path(dataDir), *month, repository)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return printJSON(report)
	}
	if len(report.Rows) == 0 {
		fmt.Println("No model attempts recorded for this period.")
		return nil
	}
	for _, row := range report.Rows {
		fmt.Printf("%s  %q (%s)  %s/%s  %d attempts  $%.6f estimated  %d unpriced\n",
			row.Month, row.Label, row.Repository[:8], row.Provider, row.Model, row.Attempts, row.EstimatedUSD, row.Unpriced)
	}
	total := report.Total
	fmt.Printf("Total  %d attempts  %d input tokens  %d output tokens  $%.6f estimated USD  %d unpriced (%d without token data)\n",
		total.Attempts, total.Input+total.CachedInput+total.CacheWrite, total.Output, total.EstimatedUSD, total.Unpriced, total.WithoutTokenData)
	return nil
}

func usageRate(arguments []string) error {
	const help = "usage: zsh-git-good usage rate <provider> <model> --input USD --output USD [--cached-input USD] [--cache-write USD]"
	if len(arguments) < 2 {
		return errors.New(help)
	}
	flags, _, _ := commonFlags("usage rate")
	input := flags.Float64("input", math.NaN(), "USD per million fresh input tokens")
	output := flags.Float64("output", math.NaN(), "USD per million output tokens")
	cached := flags.Float64("cached-input", -1, "USD per million cached input tokens")
	writes := flags.Float64("cache-write", -1, "USD per million cache write tokens")
	if err := flags.Parse(arguments[2:]); err != nil || flags.NArg() != 0 || math.IsNaN(*input) || math.IsNaN(*output) {
		return errors.New(help)
	}
	rate := usageledger.Rate{Input: *input, Output: *output}
	if *cached != -1 {
		rate.CachedInput = cached
	}
	if *writes != -1 {
		rate.CacheWrite = writes
	}
	dataDir, err := runtime.DataDir()
	if err != nil {
		return err
	}
	if err := usageledger.SetRate(usageledger.Path(dataDir), arguments[0], arguments[1], rate); err != nil {
		return err
	}
	fmt.Println("Saved the USD-per-million-token rates for", arguments[0], arguments[1])
	return nil
}
