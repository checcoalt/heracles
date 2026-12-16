package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"heracles/backend/logging"
	"heracles/backend/orchestration/diagnostics"
)

// banner is the startup art, byte for byte the art scripts/utils.sh's
// _print_ascii_banner prints (TestBannerMatchesShellHelpers).
const banner = `888    888                                   888
888    888                                   888
888    888                                   888
8888888888  .d88b.  888d888 8888b.   .d8888b 888  .d88b.  .d8888b
888    888 d8P  Y8b 888P"      "88b d88P"    888 d8P  Y8b 88K
888    888 88888888 888    .d888888 888      888 88888888 "Y8888b.
888    888 Y8b.     888    888  888 Y88b.    888 Y8b.          X88
888    888  "Y8888  888    "Y888888  "Y8888P 888  "Y8888   88888P'
`

// tagline is the one line printed under the banner.
const tagline = "Cyber-Physical Experimentation Framework"

// palette returns code when w takes color (logging.ColorsEnabled), else "",
// so every printer below renders the same line plain or colored.
func palette(w io.Writer, code string) string {
	if !logging.ColorsEnabled(w) {
		return ""
	}
	return code
}

// printBanner writes the art in the header color and the tagline dimmed,
// with the framing blank lines of _print_ascii_banner.
func printBanner(w io.Writer) {
	reset := palette(w, logging.ColorReset)
	_, _ = fmt.Fprintf(w, "\n%s%s%s\n%s%s%s\n\n", palette(w, logging.ColorHeader), banner, reset, palette(w, logging.ColorDim), tagline, reset)
}

// stage announces a startup step, runs fn, and closes the step with [OK]
// and fn's message or [FAIL] and its error, which it returns marked as
// already printed.
func stage(w io.Writer, name string, fn func() (string, error)) error {
	printStage(w, name)
	okMsg, err := fn()
	if err != nil {
		printStageResult(w, false, "", err.Error())
		return printedError{err}
	}
	printStageResult(w, true, okMsg, "")
	return nil
}

// printedError is an error a stage already printed as its [FAIL] line.
type printedError struct{ error }

// Unwrap returns the stage's error.
func (e printedError) Unwrap() error { return e.error }

// finish prints err as one [FAIL] line unless a stage already printed it,
// and returns the process exit code: 0 without an error, 2 for a refused
// command line, 1 otherwise.
func finish(w io.Writer, err error) int {
	if err == nil {
		return 0
	}
	if !errors.As(err, new(printedError)) {
		printTagged(w, "[FAIL]", logging.ColorRed, err.Error())
	}
	if errors.As(err, new(usageError)) {
		return 2
	}
	return 1
}

// printStage announces a startup step as "  > msg", untagged.
func printStage(w io.Writer, msg string) {
	_, _ = fmt.Fprintf(w, "  %s>%s %s\n", palette(w, logging.ColorCyan), palette(w, logging.ColorReset), msg)
}

// printTagged writes "  TAG    text": the tag padded to six columns so the
// text aligns, and only the tag colored (docs/cli-output.md). Each further
// line of a multi-line text becomes a continuation line.
func printTagged(w io.Writer, tag, color, text string) {
	first, rest, _ := strings.Cut(text, "\n")
	_, _ = fmt.Fprintf(w, "  %s%-6s%s %s\n", palette(w, color), tag, palette(w, logging.ColorReset), first)
	for line := range strings.SplitSeq(rest, "\n") {
		if line != "" {
			printMore(w, line)
		}
	}
}

// printMore writes an untagged continuation line, dimmed, at the column
// where tagged text starts.
func printMore(w io.Writer, text string) {
	_, _ = fmt.Fprintf(w, "         %s%s%s\n", palette(w, logging.ColorDim), text, palette(w, logging.ColorReset))
}

// printCheckResult renders one diagnostics.Result as "label - detail"
// tagged [OK], [WARN], [FAIL] or [INFO].
func printCheckResult(w io.Writer, r diagnostics.Result) {
	tag, color := "[INFO]", logging.ColorDim
	switch r.Status {
	case diagnostics.StatusOK:
		tag, color = "[OK]", logging.ColorGreen
	case diagnostics.StatusWarning:
		tag, color = "[WARN]", logging.ColorYellow
	case diagnostics.StatusError:
		tag, color = "[FAIL]", logging.ColorRed
	}
	printTagged(w, tag, color, r.Label+" - "+r.Detail)
}

// printStageResult closes a stage: [OK] and okMsg on success, [FAIL] and
// failMsg on failure.
func printStageResult(w io.Writer, ok bool, okMsg, failMsg string) {
	if ok {
		printTagged(w, "[OK]", logging.ColorGreen, okMsg)
		return
	}
	printTagged(w, "[FAIL]", logging.ColorRed, failMsg)
}
