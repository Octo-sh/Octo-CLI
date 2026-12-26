package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Octo-sh/Octo-CLI/v2/internal/intelligence"
	"github.com/spf13/cobra"
)

var planCmd = &cobra.Command{
	Use:          "plan [path]",
	Aliases:      []string{"p"},
	Short:        "Show the deterministic execution plan for a repository",
	SilenceUsage: true,
	Args:         cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "."
		if len(args) == 1 {
			path = args[0]
		}

		model, err := intelligence.Analyze(path)
		if err != nil {
			return err
		}

		model, err = applyTargetSelectionFlags(cmd, model)
		if err != nil {
			return err
		}

		plan, err := (intelligence.DeterministicPlanner{}).Plan(cmd.Context(), model)
		if err != nil {
			return err
		}

		jsonOutput, err := cmd.Flags().GetBool("json")
		if err != nil {
			return err
		}
		if jsonOutput {
			data, err := json.MarshalIndent(plan, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return nil
		}

		order, err := intelligence.TopologicalOrder(plan)
		if err != nil {
			return err
		}

		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Execution plan for %s\n\n", plan.ProjectName)
		for i, id := range order {
			step := findStep(plan, id)
			deps := "none"
			if len(step.DependsOn) > 0 {
				deps = strings.Join(step.DependsOn, ", ")
			}
			fmt.Fprintf(out, "%d. [%s] %s\n", i+1, step.Phase, step.ID)
			if step.Command != "" {
				fmt.Fprintf(out, "   command: %s\n", step.Command)
			}
			if step.WorkDir != "" {
				fmt.Fprintf(out, "   workdir: %s\n", step.WorkDir)
			}
			fmt.Fprintf(out, "   depends_on: %s\n", deps)
			fmt.Fprintf(out, "   why: %s\n\n", step.Explanation)
		}
		return nil
	},
}

func findStep(plan intelligence.ExecutionPlan, id string) intelligence.ExecutionStep {
	for _, step := range plan.Steps {
		if step.ID == id {
			return step
		}
	}
	return intelligence.ExecutionStep{}
}

// applyTargetSelectionFlags filters model according to --only and --all flags.
func applyTargetSelectionFlags(cmd *cobra.Command, model intelligence.ProjectModel) (intelligence.ProjectModel, error) {
	allFlag, _ := cmd.Flags().GetBool("all")
	onlyFlags, _ := cmd.Flags().GetStringArray("only")

	if len(onlyFlags) > 0 && allFlag {
		return model, fmt.Errorf("cannot combine --only and --all; choose either specific targets with --only or use --all")
	}

	if len(onlyFlags) > 0 || allFlag {
		sel, selErr := intelligence.ResolveSelection(model, intelligence.SelectionOptions{
			Only: onlyFlags,
			All:  allFlag,
		})
		if selErr != nil {
			return model, selErr
		}
		return sel.FilteredModel, nil
	}

	runnable := intelligence.RunnableTargets(model)
	if len(runnable) == 0 && len(model.Services) == 0 {
		sel, selErr := intelligence.ResolveSelection(model, intelligence.SelectionOptions{})
		if selErr == nil {
			return sel.FilteredModel, nil
		}
	}
	return model, nil
}

// registerTargetSelectionFlags registers consistent --all and --only flags on a command.
func registerTargetSelectionFlags(cmd *cobra.Command, verb string) {
	cmd.Flags().Bool("all", false, fmt.Sprintf("%s all discovered components and services without prompting; mutually exclusive with --only", verb))
	cmd.Flags().StringArrayP("only", "o", nil, fmt.Sprintf("%s only specific targets (e.g. --only component:web --only service:postgres); repeatable, mutually exclusive with --all", verb))
}

func init() {
	planCmd.GroupID = "main"
	planCmd.Flags().BoolP("json", "j", false, "Output the ExecutionPlan as JSON")
	registerTargetSelectionFlags(planCmd, "Plan")
	rootCmd.AddCommand(planCmd)
}
