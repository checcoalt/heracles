package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"heracles/backend/logging"
	"heracles/backend/orchestration/diagnostics"
)

// TestPrintBannerPlain checks the exact plain banner: a blank line, the art,
// a blank line, the tagline and a closing blank line.
func TestPrintBannerPlain(t *testing.T) {
	var out bytes.Buffer
	printBanner(&out)
	want := "\n" + banner + "\n" + tagline + "\n\n"
	if out.String() != want {
		t.Fatalf("printBanner() = %q, want %q", out.String(), want)
	}
}

// TestBannerMatchesShellHelpers checks scripts/utils.sh prints the same art
// and tagline, so the Go and Bash entry points open identically.
func TestBannerMatchesShellHelpers(t *testing.T) {
	data, err := os.ReadFile("../../../scripts/utils.sh")
	if err != nil {
		t.Fatalf("read scripts/utils.sh: %v", err)
	}
	shell := string(data)
	if !strings.Contains(shell, "cat <<'EOF'\n"+banner+"EOF\n") {
		t.Fatal("scripts/utils.sh _print_ascii_banner art differs from banner")
	}
	if !strings.Contains(shell, `"`+tagline+`"`) {
		t.Fatal("scripts/utils.sh _print_ascii_banner tagline differs from tagline")
	}
}

// TestPrintStagePlain checks a step in progress is "  > msg", untagged.
func TestPrintStagePlain(t *testing.T) {
	var out bytes.Buffer
	printStage(&out, "Verifying environment")
	if got, want := out.String(), "  > Verifying environment\n"; got != want {
		t.Fatalf("printStage() = %q, want %q", got, want)
	}
}

// TestPrintCheckResultRendersEveryStatus checks each diagnostics.Status gets
// its tag, padded so "label - detail" starts in the same column.
func TestPrintCheckResultRendersEveryStatus(t *testing.T) {
	cases := []struct {
		status diagnostics.Status
		want   string
	}{
		{diagnostics.StatusOK, "  [OK]   Test check - detail\n"},
		{diagnostics.StatusWarning, "  [WARN] Test check - detail\n"},
		{diagnostics.StatusError, "  [FAIL] Test check - detail\n"},
		{diagnostics.StatusInfo, "  [INFO] Test check - detail\n"},
	}
	for _, c := range cases {
		var out bytes.Buffer
		printCheckResult(&out, diagnostics.Result{Label: "Test check", Detail: "detail", Status: c.status})
		if out.String() != c.want {
			t.Fatalf("printCheckResult(%s) = %q, want %q", c.status, out.String(), c.want)
		}
	}
}

// TestPrintStageResultOkAndFail checks the line closing a stage carries the
// message of its outcome under [OK] or [FAIL].
func TestPrintStageResultOkAndFail(t *testing.T) {
	var ok bytes.Buffer
	printStageResult(&ok, true, "all good", "unused")
	if got, want := ok.String(), "  [OK]   all good\n"; got != want {
		t.Fatalf("printStageResult(true) = %q, want %q", got, want)
	}

	var fail bytes.Buffer
	printStageResult(&fail, false, "unused", "went wrong")
	if got, want := fail.String(), "  [FAIL] went wrong\n"; got != want {
		t.Fatalf("printStageResult(false) = %q, want %q", got, want)
	}
}

// TestPrintTaggedContinuesExtraLines checks a multi-line text keeps the tag
// on its first line and prints the others as continuation lines.
func TestPrintTaggedContinuesExtraLines(t *testing.T) {
	var out bytes.Buffer
	printTagged(&out, "[FAIL]", logging.ColorRed, "first\nsecond\n\nthird")
	want := "  [FAIL] first\n         second\n         third\n"
	if out.String() != want {
		t.Fatalf("printTagged = %q, want %q", out.String(), want)
	}
}

// TestStage checks a stage opens with its step marker and closes with [OK]
// and the message, or [FAIL] and the error, returned marked as printed.
func TestStage(t *testing.T) {
	var ok bytes.Buffer
	if err := stage(&ok, "Loading", func() (string, error) { return "loaded", nil }); err != nil {
		t.Fatalf("stage = %v, want nil", err)
	}
	if want := "  > Loading\n  [OK]   loaded\n"; ok.String() != want {
		t.Fatalf("stage output = %q, want %q", ok.String(), want)
	}

	var fail bytes.Buffer
	boom := errors.New("boom")
	err := stage(&fail, "Loading", func() (string, error) { return "unused", boom })
	if !errors.Is(err, boom) || !errors.As(err, new(printedError)) {
		t.Fatalf("stage = %v, want boom marked as printed", err)
	}
	if want := "  > Loading\n  [FAIL] boom\n"; fail.String() != want {
		t.Fatalf("stage output = %q, want %q", fail.String(), want)
	}
}

// TestFinish checks the exit code (2 for a refused command line, 1 for any
// other error) and that an error is printed once: by finish unless a stage
// already did.
func TestFinish(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
		want     string
	}{
		{"success", nil, 0, ""},
		{"unprinted error", errors.New("boom"), 1, "  [FAIL] boom\n"},
		{"joined errors", errors.Join(errors.New("serve"), errors.New("teardown")), 1, "  [FAIL] serve\n         teardown\n"},
		{"printed by a stage", printedError{errors.New("boom")}, 1, ""},
		{"refused command line", usageError{errUsage}, 2, "  [FAIL] usage: heracles [-config path [-migrate-config]]\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			if code := finish(&out, c.err); code != c.wantCode || out.String() != c.want {
				t.Fatalf("finish = %d, %q; want %d, %q", code, out.String(), c.wantCode, c.want)
			}
		})
	}
}

// TestPaletteFollowsTheTerminalRule checks a terminal-like file gets the
// code unless NO_COLOR is set, and a buffer never does.
func TestPaletteFollowsTheTerminalRule(t *testing.T) {
	tty, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tty.Close() }()
	t.Setenv("NO_COLOR", "")
	if got := palette(tty, logging.ColorRed); got != logging.ColorRed {
		t.Fatalf("palette(character device) = %q, want the code", got)
	}
	if got := palette(&bytes.Buffer{}, logging.ColorRed); got != "" {
		t.Fatalf("palette(buffer) = %q, want none", got)
	}
	t.Setenv("NO_COLOR", "1")
	if got := palette(tty, logging.ColorRed); got != "" {
		t.Fatalf("palette with NO_COLOR = %q, want none", got)
	}
}
