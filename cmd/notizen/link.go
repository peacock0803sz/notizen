package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/peacock0803sz/notizen/internal/agentlink"
	"github.com/peacock0803sz/notizen/internal/config"
	"github.com/spf13/cobra"
)

var linkCmd = &cobra.Command{
	Use:   "link [repo-path]",
	Short: "Keep a repo's agent documents in notizen via symlinks in the repo",
	Long: `Keep a repository's agent documents in notizen.

The documents live in <root>/source/Agents/<Category>/<owner>/<repo>/ and the
repository gets symlinks pointing there:

  specs/            -> Agents/Specs/<owner>/<repo>/        (only with .specify/)
  docs/superpowers/ -> Agents/Superpowers/<owner>/<repo>/

The command is idempotent and safe to run from an agent session-start hook:
existing real directories and unrelated symlinks are never touched, and a
path that cannot be linked (no git work tree, no origin remote, no notizen
source directory) is a no-op that exits 0.`,
	Args: cobra.MaximumNArgs(1),
	// Hook output ends up in front of the user or the agent; a usage dump
	// on an I/O error would only be noise.
	SilenceUsage: true,
	RunE:         runLink,
}

func init() {
	linkCmd.Flags().StringP("name", "n", "", "Override the auto-detected owner/repo")
	linkCmd.Flags().BoolP("verbose", "v", false, "Also report unchanged and skipped links")
}

func runLink(cmd *cobra.Command, args []string) error {
	name, _ := cmd.Flags().GetString("name")
	verbose, _ := cmd.Flags().GetBool("verbose")
	out := cmd.OutOrStdout()
	note := func(format string, a ...any) error {
		if !verbose {
			return nil
		}
		_, err := fmt.Fprintf(out, format+"\n", a...)
		return err
	}

	// Unlike the other commands this one must not create the root: a hook
	// running on a machine without the notizen data would otherwise leave a
	// stray directory where the data is expected to be cloned later.
	flagValue, _ := rootCmd.PersistentFlags().GetString("root")
	root, err := config.ResolveRoot(flagValue)
	if err != nil {
		return fmt.Errorf("could not resolve root directory: %w", err)
	}
	sourceDir := filepath.Join(root, "source")
	if info, err := os.Stat(sourceDir); err != nil || !info.IsDir() {
		return note("Skipped: source directory %s not found", sourceDir)
	}

	repoPath := "."
	if len(args) == 1 {
		repoPath = args[0]
	}
	results, err := agentlink.Link(sourceDir, repoPath, name)
	for _, r := range results {
		var perr error
		switch r.Status {
		case agentlink.StatusLinked:
			_, perr = fmt.Fprintf(out, "Linked %s: %s -> %s\n", r.Kind, r.Link, r.Target)
		case agentlink.StatusRelinked:
			_, perr = fmt.Fprintf(out, "Relinked %s: %s -> %s\n", r.Kind, r.Link, r.Target)
		case agentlink.StatusUnchanged:
			perr = note("Unchanged %s: %s", r.Kind, r.Link)
		default:
			perr = note("Skipped %s: %s", r.Kind, r.Reason)
		}
		if perr != nil {
			return perr
		}
	}
	if errors.Is(err, agentlink.ErrNotApplicable) {
		return note("Skipped: %v", err)
	}
	return err
}
