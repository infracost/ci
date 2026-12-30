package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/ci/v2/internal/api"
	"github.com/infracost/ci/v2/internal/api/events"
	"github.com/infracost/ci/v2/internal/commands"
	"github.com/infracost/ci/v2/internal/config"
	"github.com/infracost/ci/v2/internal/version"
	"github.com/infracost/cli/pkg/config/process"
	"github.com/infracost/cli/pkg/stacktrace"
	"github.com/infracost/go-proto/pkg/diagnostic"
	parserpb "github.com/infracost/proto/gen/go/infracost/parser"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func main() {
	os.Exit(run())
}

func run() int {
	var diags *diagnostic.Diagnostics
	cfg := new(config.Config)
	defer func() {
		if r := recover(); r != nil {
			_ = analytics.TrackInfracostError(context.Background(), newTracker(context.Background(), cfg), analytics.InfracostErrorProperties{
				Error:      new(fmt.Sprint(r)),
				Stacktrace: new(stacktrace.Sanitize(debug.Stack(), "github.com/infracost/cli/", "github.com/infracost/ci/v2/")),
			})
			_, _ = fmt.Fprintf(os.Stderr, "An unexpected error occurred. This is a bug in Infracost, please report it at https://github.com/infracost/infracost/issues\n\n")
			_, _ = fmt.Fprintf(os.Stderr, "panic: %v\n\n%s\n", r, debug.Stack())
			os.Exit(1)
		}
	}()

	cmd := &cobra.Command{
		Use:     "infracost-ci",
		Version: version.Version,
		Short:   "Cloud cost estimates for IaC in your CI pipeline",
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			events.RegisterMetadata("command", cmd.Name())
			events.RegisterMetadata("flags", func() []string {
				var flags []string
				cmd.Flags().Visit(func(flag *pflag.Flag) {
					flags = append(flags, flag.Name)
				})
				return flags
			}())
			// Visit only sees flags set on the command line, so an
			// env-driven run would otherwise report nothing at all.
			events.RegisterMetadata("vcsEnv", commands.VCSEnvNames())

			process.Process(cfg)
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	// Before AddCommand: each subcommand registers its VCS flags with the
	// hydrated value as the default, which is the pre-env zero value if the
	// commands are built first.
	diags = diags.Merge(process.PreProcess(cfg, cmd.PersistentFlags()))

	// Between the two: the flag defaults below read cfg.VCS, and an
	// INFRACOST_VCS_* hydrated above must still win over the platform.
	cfg.VCSInferences = config.InferVCS(cfg)

	var results commands.ScanResult
	cmd.AddCommand(commands.Diff(cfg, &results))
	cmd.AddCommand(commands.Scan(cfg))
	cmd.AddCommand(commands.Status(cfg))
	cmd.AddCommand(commands.Plugins(cfg))

	if diags.Critical().Len() > 0 {
		for _, diag := range diags.Critical().Unwrap() {
			_, _ = fmt.Fprintf(os.Stderr, "%s\n", diag.FormatMessage())
		}
		trackCriticalDiagnostics(context.Background(), newTracker(context.Background(), cfg), diags)
		return 1
	}

	// Held rather than printed here: the error itself is written below, out of
	// the diagnostics, so printing the hint now would put the fix above the
	// problem it answers.
	var inputHint string
	if err := cmd.Execute(); err != nil {
		inputHint = commands.UnknownInputHint(err)
		diags = diags.Add(diagnostic.FromError(parserpb.DiagnosticType_DIAGNOSTIC_TYPE_UNSPECIFIED, err))
	}
	if diags.Critical().Len() > 0 {
		for _, diag := range diags.Critical().Unwrap() {
			_, _ = fmt.Fprintf(os.Stderr, "%s\n", diag.FormatMessage())
		}
		// The root command silences cobra's own usage block and error, so this
		// is the only thing that names a fix for an unknown command or flag.
		if inputHint != "" {
			_, _ = fmt.Fprintln(os.Stderr, inputHint)
		}
		trackCriticalDiagnostics(context.Background(), newTracker(context.Background(), cfg), diags)
		return 1
	}

	if results.BlockPR {
		for _, reason := range results.Reasons {
			_, _ = fmt.Fprintf(os.Stderr, "Blocking: %s\n", reason)
		}
		return 1
	}

	return 0
}

func newTracker(ctx context.Context, cfg *config.Config) analytics.AnalyticsClient {
	return cfg.Events.Tracker(api.Client(ctx, cfg.Auth.TokenFromCache(ctx), cfg.OrgID))
}

func trackCriticalDiagnostics(ctx context.Context, tracker analytics.AnalyticsClient, diags *diagnostic.Diagnostics) {
	for _, diag := range diags.Critical().Unwrap() {
		_ = analytics.TrackInfracostError(ctx, tracker, analytics.InfracostErrorProperties{
			Error: new(diag.String()),
		})
	}
}
