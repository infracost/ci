package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ChangedLines returns the lines head adds or changes in each of paths,
// compared with base, as a func that reports whether a path's line is one of
// them. baseDir and headDir are checkouts of the two commits, and paths are
// relative to both. A file that's only on head is all added; a path that
// isn't on head, or isn't local to the checkout, has no changed lines.
//
// Each file is compared with git diff --no-index, so the two checkouts don't
// need to share history.
func ChangedLines(ctx context.Context, baseDir, headDir string, paths []string) (func(path string, line int) bool, error) {
	changed := map[string]map[int]bool{}
	seen := map[string]bool{}
	for _, path := range paths {
		if path == "" || seen[path] || !filepath.IsLocal(path) {
			continue
		}
		seen[path] = true

		headFile := filepath.Join(headDir, path)
		if !isFile(headFile) {
			continue
		}
		baseFile := filepath.Join(baseDir, path)
		if !isFile(baseFile) {
			baseFile = os.DevNull
		}
		lines, err := diffChangedLines(ctx, baseFile, headFile)
		if err != nil {
			return nil, fmt.Errorf("diffing %s: %w", path, err)
		}
		if len(lines) > 0 {
			changed[path] = lines
		}
	}
	return func(path string, line int) bool { return changed[path][line] }, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// diffChangedLines returns the lines of head that differ from base.
func diffChangedLines(ctx context.Context, base, head string) (map[int]bool, error) {
	// External diff drivers and textconv are off, so nothing in the checkout
	// runs; only the hunk headers are read.
	args := hardenedArgs("diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--unified=0", "--", base, head)
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- args are controlled by caller
	// --no-index still finds the repo at the cwd (the workspace checkout) and
	// applies its config and attributes, so a clean filter there would run.
	// With no repo, none of them apply.
	cmd.Env = append(os.Environ(), "GIT_DIR=/nonexistent")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	// --no-index exits 1 when the files differ.
	var exitErr *exec.ExitError
	if err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() != 1) {
		return nil, fmt.Errorf("git diff failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseChangedLines(&stdout)
}

// parseChangedLines reads the new side of each hunk of a --unified=0 diff of
// one file.
func parseChangedLines(diff *bytes.Buffer) (map[int]bool, error) {
	lines := map[int]bool{}
	scanner := bufio.NewScanner(diff)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "@@ ") {
			continue
		}
		start, count, ok := parseHunkHeader(line)
		if !ok {
			continue
		}
		for i := start; i < start+count; i++ {
			lines[i] = true
		}
	}
	return lines, scanner.Err()
}

// parseHunkHeader returns the new-side range of "@@ -a,b +c,d @@".
func parseHunkHeader(line string) (start, count int, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, false
	}
	startStr, countStr, hasCount := strings.Cut(strings.TrimPrefix(fields[2], "+"), ",")
	start, err := strconv.Atoi(startStr)
	if err != nil {
		return 0, 0, false
	}
	count = 1
	if hasCount {
		if count, err = strconv.Atoi(countStr); err != nil {
			return 0, 0, false
		}
	}
	return start, count, true
}
