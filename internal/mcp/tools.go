package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Octo-sh/Octo-CLI/v2/internal/intelligence"
)

// DefaultTools returns the v2.0.0 MCP tool surface: inspect, run-and-verify, and diagnose.
func DefaultTools() []Tool {
	return []Tool{
		{
			Name:        "octo_inspect",
			Description: "Analyze a repository to detect language, framework, runtime version, package manager, services, and execution confidence.",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]Property{
					"path": {
						Type:        "string",
						Description: "Path to the repository directory (defaults to current working directory).",
					},
				},
			},
		},
		{
			Name:        "octo_run_and_verify",
			Description: "Execute the deterministic plan for a repository, verifying startup and health, and capturing active processes with strict process-group teardown.",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]Property{
					"path": {
						Type:        "string",
						Description: "Path to the repository directory (defaults to current working directory).",
					},
					"detach": {
						Type:        "boolean",
						Description: "Run long-running services in the background (detached mode).",
					},
					"sandbox": {
						Type:        "boolean",
						Description: "Run plan steps inside an ephemeral container (Docker or Podman) for environment isolation.",
					},
					"timeout": {
						Type:        "integer",
						Description: "Optional timeout in seconds for execution and verification (default: 30s in attached mode, 60s in detached mode).",
					},
					"only": {
						Type:        "array",
						Description: "Optional list of target selectors to execute (e.g. ['component:web', 'service:postgres']).",
						Items: &Property{
							Type: "string",
						},
					},
					"all": {
						Type:        "boolean",
						Description: "Run all detected runnable targets without selection.",
					},
					"log_dir": {
						Type:        "string",
						Description: "Optional custom directory for persistent process logs (default: OS temp directory).",
					},
				},
			},
		},
		{
			Name:        "octo_diagnose",
			Description: "Explain the evidence behind decisions and analyze failures for a repository.",
			InputSchema: ToolInputSchema{
				Type: "object",
				Properties: map[string]Property{
					"path": {
						Type:        "string",
						Description: "Path to the repository directory (defaults to current working directory).",
					},
				},
			},
		},
	}
}

func ExecuteTool(ctx context.Context, name string, args map[string]interface{}) (CallToolResult, error) {
	switch name {
	case "octo_inspect":
		return handleInspect(ctx, args)
	case "octo_run_and_verify":
		return handleRunAndVerify(ctx, args)
	case "octo_diagnose":
		return handleDiagnose(ctx, args)
	default:
		return CallToolResult{
			IsError: true,
			Content: []ContentItem{{
				Type: "text",
				Text: fmt.Sprintf("unknown tool %q", name),
			}},
		}, nil
	}
}

func handleInspect(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	target, err := resolvePath(args)
	if err != nil {
		return toolError(err.Error()), nil
	}

	model, err := intelligence.Analyze(target)
	if err != nil {
		return toolError(fmt.Sprintf("analysis failed: %v", err)), nil
	}

	data, err := json.MarshalIndent(model, "", "  ")
	if err != nil {
		return toolError(fmt.Sprintf("failed to serialize model: %v", err)), nil
	}

	return CallToolResult{
		Content: []ContentItem{{
			Type: "text",
			Text: string(data),
		}},
	}, nil
}

func parseSelectionOptions(args map[string]interface{}) (intelligence.SelectionOptions, error) {
	opts := intelligence.SelectionOptions{}
	if allVal, ok := args["all"].(bool); ok {
		opts.All = allVal
	}

	if onlyVal, ok := args["only"]; ok && onlyVal != nil {
		switch v := onlyVal.(type) {
		case []string:
			opts.Only = v
		case []interface{}:
			for _, item := range v {
				if s, ok := item.(string); ok {
					opts.Only = append(opts.Only, s)
				} else {
					return opts, fmt.Errorf("invalid 'only' selector: expected string, got %T", item)
				}
			}
		case string:
			if strings.TrimSpace(v) != "" {
				opts.Only = []string{strings.TrimSpace(v)}
			}
		default:
			return opts, fmt.Errorf("invalid 'only' argument: expected array of strings, got %T", onlyVal)
		}
	}

	if len(opts.Only) > 0 && opts.All {
		return opts, fmt.Errorf("cannot combine 'only' and 'all'; choose either specific targets or 'all'")
	}

	return opts, nil
}

type PlanResult struct {
	intelligence.ExecutionPlan
	Decisions []intelligence.DecisionTrace `json:"decisions,omitempty"`
}

type TopologyResult struct {
	intelligence.TopologyGraph
	Components []intelligence.Component             `json:"components,omitempty"`
	Services   []intelligence.Service               `json:"services,omitempty"`
	Bindings   []intelligence.EnvironmentResolution `json:"bindings,omitempty"`
}

type EnvCheckResult struct {
	ProjectName     string                                  `json:"project_name"`
	TotalVariables  int                                     `json:"total_variables"`
	Present         []string                                `json:"present"`
	MissingRequired []string                                `json:"missing_required"`
	MissingOptional []string                                `json:"missing_optional"`
	CriticalMissing []string                                `json:"critical_missing,omitempty"`
	MissingBindings []intelligence.MissingBindingDiagnostic `json:"missing_bindings,omitempty"`
	Template        string                                  `json:"template,omitempty"`
}

func handleRunAndVerify(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	target, err := resolvePath(args)
	if err != nil {
		return toolError(err.Error()), nil
	}

	detach := false
	if d, ok := args["detach"].(bool); ok {
		detach = d
	}

	// Bounded execution timeout for agent safety (default: 30s in attached mode, 60s in detached mode)
	timeoutSec := 30
	if detach {
		timeoutSec = 60
	}
	if tVal, ok := args["timeout"].(float64); ok && tVal > 0 {
		timeoutSec = int(tVal)
	} else if tVal, ok := args["timeout"].(int); ok && tVal > 0 {
		timeoutSec = tVal
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	model, err := intelligence.Analyze(target)
	if err != nil {
		return toolError(fmt.Sprintf("analysis failed: %v", err)), nil
	}

	lock, err := intelligence.LoadOctoLock(target)
	if err != nil {
		return toolError(fmt.Sprintf("failed to read lockfile: %v", err)), nil
	}

	_, _ = intelligence.ApplyVerifiedStrategies(target, &model, lock)

	selOpts, err := parseSelectionOptions(args)
	if err != nil {
		return toolError(err.Error()), nil
	}

	selection, err := intelligence.ResolveSelection(model, selOpts)
	if err != nil {
		return toolError(err.Error()), nil
	}
	model = selection.FilteredModel

	planner := intelligence.DeterministicPlanner{}
	plan, err := planner.Plan(execCtx, model)
	if err != nil {
		return toolError(fmt.Sprintf("planning failed: %v", err)), nil
	}

	env, err := intelligence.ResolveProjectEnvironment(target, model)
	if err != nil {
		return toolError(fmt.Sprintf("environment resolution failed: %v", err)), nil
	}

	sandbox, _ := args["sandbox"].(bool)
	var logDir string
	if ld, ok := args["log_dir"].(string); ok && ld != "" {
		logDir = ld
	}
	opts := intelligence.ExecutionOptions{
		Detach:     detach,
		VerifyOnly: !detach,
		Silent:     true,
		Sandbox:    sandbox,
		LogDir:     logDir,
		// Record the lock at the same verified-startup checkpoint as the CLI.
		// A persistence failure fails the run instead of being swallowed.
		OnVerifiedStartup: func(rep intelligence.ExecutionReport) error {
			updated, err := intelligence.RecordVerifiedStrategiesWithLock(target, model, plan, rep, lock)
			if err != nil {
				return err
			}
			lock = updated
			return nil
		},
	}

	resolver := intelligence.NewRuntimeResolverWithOptions(intelligence.RuntimeResolverOptions{
		Sandbox: sandbox,
		Root:    target,
	})
	report := intelligence.ExecutePlanReportWithOptions(execCtx, model, plan, resolver, env, opts)

	if report.Success && detach {
		if err := intelligence.SaveDetachedState(target, report); err != nil {
			report.Success = false
			report.FailureReason = fmt.Sprintf("failed to save detached state: %v", err)
		}
	} else if !detach && len(report.ActiveProcesses) > 0 {
		// In attached/smoke-check verification mode, tear down active processes cleanly
		// using process groups so no background processes or child processes leak.
		teardownOpts := opts
		teardownOpts.OwnedServices = report.OwnedServices
		_ = intelligence.TeardownExecution(model, plan, report.RunningHandles(), teardownOpts)
		report.TeardownPerformed = true
	}

	var payload any = report
	if !report.Success {
		payload = compactRunFailure(report)
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return toolError(fmt.Sprintf("failed to serialize report: %v", err)), nil
	}

	return CallToolResult{
		IsError: !report.Success,
		Content: []ContentItem{{
			Type: "text",
			Text: string(data),
		}},
	}, nil
}

// RunFailureSummary is a compact, agent-friendly error payload returned by octo_run_and_verify
// so failures do not dump the full ExecutionPlan/topology/decisions graph into tool output.
type RunFailureSummary struct {
	ProjectName       string                             `json:"project_name"`
	Success           bool                               `json:"success"`
	VerifiedStartup   bool                               `json:"verified_startup"`
	ErrorCode         intelligence.FailureCode           `json:"error_code,omitempty"`
	FailureReason     string                             `json:"failure_reason,omitempty"`
	RootCause         string                             `json:"root_cause,omitempty"`
	SuggestedFix      string                             `json:"suggested_fix,omitempty"`
	FailedSteps       []intelligence.ExecutionStepResult `json:"failed_steps,omitempty"`
	Failures          []intelligence.ExecutionFailure    `json:"failures,omitempty"`
	ActiveProcesses   []intelligence.ActiveProcess       `json:"active_processes,omitempty"`
	LogDir            string                             `json:"log_dir,omitempty"`
	TeardownPerformed bool                               `json:"teardown_performed,omitempty"`
	Hint              string                             `json:"hint,omitempty"`
}

func compactRunFailure(report intelligence.ExecutionReport) RunFailureSummary {
	var failedSteps []intelligence.ExecutionStepResult
	for _, s := range report.Steps {
		if s.Status == intelligence.StepFailed || s.Status == intelligence.StepStartedNotConfirmed {
			failedSteps = append(failedSteps, s)
		}
	}
	return RunFailureSummary{
		ProjectName:       report.ProjectName,
		Success:           false,
		VerifiedStartup:   report.VerifiedStartup,
		ErrorCode:         report.ErrorCode,
		FailureReason:     report.FailureReason,
		RootCause:         report.RootCause,
		SuggestedFix:      report.SuggestedFix,
		FailedSteps:       failedSteps,
		Failures:          report.Failures,
		ActiveProcesses:   report.ActiveProcesses,
		LogDir:            report.LogDir,
		TeardownPerformed: report.TeardownPerformed,
		Hint:              "Use octo://execution-plan or octo_diagnose for full plan and decision details.",
	}
}

type DiagnosisResult struct {
	ProjectName     string                       `json:"project_name"`
	Language        string                       `json:"language"`
	Framework       string                       `json:"framework,omitempty"`
	Confidence      float64                      `json:"confidence"`
	Decisions       []intelligence.DecisionTrace `json:"decisions"`
	Evidence        []intelligence.Evidence      `json:"evidence"`
	ActiveProcesses []intelligence.ActiveProcess `json:"active_processes,omitempty"`
}

func handleDiagnose(ctx context.Context, args map[string]interface{}) (CallToolResult, error) {
	target, err := resolvePath(args)
	if err != nil {
		return toolError(err.Error()), nil
	}

	model, err := intelligence.Analyze(target)
	if err != nil {
		return toolError(fmt.Sprintf("analysis failed: %v", err)), nil
	}

	planner := intelligence.DeterministicPlanner{}
	plan, err := planner.Plan(ctx, model)
	if err != nil {
		return toolError(fmt.Sprintf("planning failed: %v", err)), nil
	}

	decisions := intelligence.BuildDecisionTrace(model, plan)
	diagnosis := DiagnosisResult{
		ProjectName: model.Name,
		Language:    model.Language,
		Framework:   model.Framework,
		Confidence:  model.Confidence,
		Decisions:   decisions,
		Evidence:    model.Evidence,
	}

	data, err := json.MarshalIndent(diagnosis, "", "  ")
	if err != nil {
		return toolError(fmt.Sprintf("failed to serialize diagnosis: %v", err)), nil
	}

	return CallToolResult{
		Content: []ContentItem{{
			Type: "text",
			Text: string(data),
		}},
	}, nil
}

func resolvePath(args map[string]interface{}) (string, error) {
	p := "."
	if val, ok := args["path"].(string); ok && val != "" {
		p = val
	}
	return filepath.Abs(p)
}

func toolError(msg string) CallToolResult {
	return CallToolResult{
		IsError: true,
		Content: []ContentItem{{
			Type: "text",
			Text: msg,
		}},
	}
}
