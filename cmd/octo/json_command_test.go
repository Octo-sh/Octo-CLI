package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func runJSONCommand(t *testing.T, name string, config string, result any) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".octo.yaml"), []byte(config), 0644); err != nil {
		t.Fatal(err)
	}

	cmd, _, err := rootCmd.Find([]string{name})
	if err != nil {
		t.Fatal(err)
	}
	out := rootCmd.OutOrStdout()
	if out == os.Stdout {
		out = nil
	}
	flag := cmd.Flags().Lookup("json")
	if flag == nil {
		t.Fatalf("%s has no --json flag", name)
	}
	value, changed := flag.Value.String(), flag.Changed
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(out)
		_ = flag.Value.Set(value)
		flag.Changed = changed
	})

	// env uses Cobra's writer and graph writes directly to stdout.
	rootCmd.SetOut(nil)
	rootCmd.SetArgs([]string{name, dir, "--json"})
	output := captureStdout(t, func() { err = rootCmd.Execute() })
	if err != nil {
		t.Fatalf("%s --json: %v", name, err)
	}
	if err := json.Unmarshal([]byte(output), result); err != nil {
		t.Fatalf("%s --json returned invalid JSON: %v\n%s", name, err, output)
	}
}
