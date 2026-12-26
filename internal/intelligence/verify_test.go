package intelligence

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestBuildVerificationChecksForResolvedPort(t *testing.T) {
	model := ProjectModel{}
	plan := ExecutionPlan{Ports: []PortAssignment{{Component: "web", Requested: 3000, Resolved: 3001, Automatic: true}}}
	checks := BuildVerificationChecks(model, plan)
	if len(checks) != 1 {
		t.Fatalf("checks=%+v", checks)
	}
	if checks[0].ID != "port.web" || checks[0].Port != 3001 {
		t.Fatalf("check=%+v", checks[0])
	}
}

func TestVerifyReachablePort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	port := listener.Addr().(*net.TCPAddr).Port
	results, err := Verify(context.Background(), []VerificationCheck{{
		ID: "port.web", Kind: VerificationPort, Component: "web",
		Host: "127.0.0.1", Port: port, Timeout: time.Second,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].Passed {
		t.Fatalf("results=%+v", results)
	}
}

func TestVerifyReportsUnavailablePort(t *testing.T) {
	port := freeTestPort(t)
	results, err := Verify(context.Background(), []VerificationCheck{{
		ID: "port.web", Kind: VerificationPort, Component: "web",
		Host: "127.0.0.1", Port: port, Timeout: 100 * time.Millisecond,
	}})
	if err == nil {
		t.Fatal("expected verification failure")
	}
	if len(results) != 1 || results[0].Passed {
		t.Fatalf("expected 1 failed result, got %+v", results)
	}
	// A free port refusing connections means nothing is listening yet, not a port conflict.
	if results[0].ErrorCode != FailureHealthcheckTimeout {
		t.Fatalf("expected ErrorCode FailureHealthcheckTimeout, got %s", results[0].ErrorCode)
	}
	if results[0].RootCause == "" || results[0].SuggestedFix == "" {
		t.Fatalf("expected RootCause and SuggestedFix, got %+v", results[0])
	}
}

func TestHTTPVerificationProviderDiagnostics(t *testing.T) {
	port := freeTestPort(t)
	provider := &HTTPVerificationProvider{}
	res, err := provider.Verify(context.Background(), VerificationCheck{
		ID: "http.web", Kind: VerificationHTTP, Component: "web",
		Host: "127.0.0.1", Port: port, Path: "/healthz", Timeout: 100 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected HTTP verification failure for unreachable port")
	}
	if res.Passed {
		t.Fatal("expected check to fail")
	}
	if res.ErrorCode == "" || res.RootCause == "" || res.SuggestedFix == "" {
		t.Fatalf("expected diagnostic details, got %+v", res)
	}
}

func TestVerificationRegistryUnknownKindFailsClosed(t *testing.T) {
	r := NewVerificationRegistry()
	results, err := r.Verify(context.Background(), []VerificationCheck{{ID: "typo-check", Kind: VerificationKind("not-a-real-kind")}})
	if err == nil {
		t.Fatal("expected error for unknown verification kind, got nil")
	}
	if len(results) != 1 || results[0].Passed {
		t.Fatalf("expected one non-passing result, got %+v", results)
	}
	if results[0].CheckID != "typo-check" {
		t.Fatalf("unexpected check id %q", results[0].CheckID)
	}
}
